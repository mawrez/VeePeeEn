#!/usr/bin/env bash
# Publish a VeePeeEn release to the release channel repo (mawrez/VeePeeEn-releases, private).
#
#   scripts/publish-release.sh 1.2.0
#
# 1. reads release v<ver> of the private source repo (mawrez/VeePeeEn) via the GitHub API and
#    downloads its assets (setup.exe, win64 zip, APKs; files >= 100 MB are skipped, git can't hold them)
# 2. clones the releases repo, commits the files under v<ver>/ plus latest.json and README.md
#    (and the release workflow from releases-repo-template/ if the repo doesn't have it yet)
# 3. pushes to main -> the releases repo's own workflow creates GitHub release v<ver> from v<ver>/
# 4. waits for that release and checks the setup.exe asset (skip with WAIT=0)
#
# Auth: in Hark's sandbox the GitHub credential is added on the wire (run with the github
# credential); elsewhere export GITHUB_TOKEN (needs read on the source repo, write on the
# releases repo). Requires: curl, jq, git, sha256sum.
#
# Env: SRC_REPO (mawrez/VeePeeEn), REL_REPO (mawrez/VeePeeEn-releases), WORKDIR (mktemp),
#      INCLUDE_ANDROID (1), NOTES_FILE (default: the source release body), DRY_RUN (0: push),
#      WAIT (1), GIT_NAME / GIT_EMAIL (commit identity).
set -euo pipefail

VER="${1:-}"
VER="${VER#v}"
[[ "$VER" =~ ^[0-9]+\.[0-9]+\.[0-9]+([-.][0-9A-Za-z.]+)?$ ]] || { echo "usage: $0 <version, e.g. 1.2.0>" >&2; exit 2; }
TAG="v$VER"
SRC_REPO="${SRC_REPO:-mawrez/VeePeeEn}"
REL_REPO="${REL_REPO:-mawrez/VeePeeEn-releases}"
INCLUDE_ANDROID="${INCLUDE_ANDROID:-1}"
DRY_RUN="${DRY_RUN:-0}"
WAIT="${WAIT:-1}"
GIT_NAME="${GIT_NAME:-VeePeeEn release}"
GIT_EMAIL="${GIT_EMAIL:-veepeeen-release@users.noreply.github.com}"
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WORKDIR="${WORKDIR:-$(mktemp -d)}"
mkdir -p "$WORKDIR"
MAX_BYTES=$((100 * 1000 * 1000 - 1))
API="${GITHUB_API:-https://api.github.com}"

auth=()
[ -n "${GITHUB_TOKEN:-}" ] && auth=(-H "Authorization: Bearer $GITHUB_TOKEN")
gh_api() { # path [accept]
  curl -fsSL --retry 3 "${auth[@]}" -H "Accept: ${2:-application/vnd.github+json}" \
    -H "X-GitHub-Api-Version: 2022-11-28" "$API$1"
}
cacert=()
[ -n "${SSL_CERT_FILE:-}" ] && cacert=(-c "http.sslCAInfo=$SSL_CERT_FILE")
git_auth=()
[ -n "${GITHUB_TOKEN:-}" ] && git_auth=(-c "http.extraHeader=Authorization: Basic $(printf 'x-access-token:%s' "$GITHUB_TOKEN" | base64 -w0)")

echo "==> source release $SRC_REPO@$TAG"
rel_json="$WORKDIR/src-release.json"
gh_api "/repos/$SRC_REPO/releases/tags/$TAG" > "$rel_json"
pub="$(jq -r '.published_at // .created_at' "$rel_json")"
outdir="$WORKDIR/$TAG"
mkdir -p "$outdir"

jq -c '.assets[] | {id, name, size}' "$rel_json" | while read -r a; do
  id=$(jq -r .id <<<"$a"); name=$(jq -r .name <<<"$a"); size=$(jq -r .size <<<"$a")
  case "$name" in
    *-setup.exe|*win64*.zip) ;;
    *.apk) [ "$INCLUDE_ANDROID" = 1 ] || { echo "    skip $name (INCLUDE_ANDROID=0)"; continue; } ;;
    *) echo "    skip $name"; continue ;;
  esac
  if [ "$size" -gt "$MAX_BYTES" ]; then echo "    SKIP $name: $size bytes (>= 100 MB, too big for git)"; continue; fi
  echo "    download $name ($((size / 1048576)) MB)"
  curl -fsSL --retry 3 "${auth[@]}" -H "Accept: application/octet-stream" -H "X-GitHub-Api-Version: 2022-11-28" \
    -o "$outdir/$name" "$API/repos/$SRC_REPO/releases/assets/$id"
  [ "$(stat -c %s "$outdir/$name")" = "$size" ] || { echo "size mismatch for $name" >&2; exit 1; }
done

setup="VeePeeEn-$VER-setup.exe"
[ -f "$outdir/$setup" ] || { echo "release $TAG has no $setup (did the Windows CI attach it?)" >&2; exit 1; }

asset_json() { # file -> {name,path,url,sha256,size}
  local f="$1" n; n="$(basename "$f")"
  jq -n --arg name "$n" --arg path "$TAG/$n" \
    --arg url "https://github.com/$REL_REPO/releases/download/$TAG/$n" \
    --arg sha "$(sha256sum "$f" | cut -d' ' -f1)" --argjson size "$(stat -c %s "$f")" \
    '{name: $name, path: $path, url: $url, sha256: $sha, size: $size}'
}

notes="$WORKDIR/notes.md"
if [ -n "${NOTES_FILE:-}" ]; then cp "$NOTES_FILE" "$notes"; else jq -r '.body // ""' "$rel_json" > "$notes"; fi

android='{}'
for f in "$outdir"/*.apk; do
  [ -e "$f" ] || continue
  key="$(basename "$f" .apk)"; key="${key#VeePeeEn-android-}"
  android="$(jq --arg k "$key" --argjson v "$(asset_json "$f")" '. + {($k): $v}' <<<"$android")"
done
zip_json='null'
for f in "$outdir"/*win64*.zip; do [ -e "$f" ] && zip_json="$(asset_json "$f")"; done

echo "==> releases repo $REL_REPO"
repo="$WORKDIR/releases"
rm -rf "$repo"
git "${cacert[@]}" "${git_auth[@]}" clone --quiet "${REL_REMOTE:-https://github.com/$REL_REPO.git}" "$repo"
cd "$repo"
git checkout -q -B main
mkdir -p "$TAG" .github/workflows
cp "$outdir"/* "$TAG/"
[ -f .github/workflows/release.yml ] || cp "$HERE/releases-repo-template/.github/workflows/release.yml" .github/workflows/release.yml

jq -n --arg v "$VER" --arg tag "$TAG" --arg pub "$pub" --rawfile notes "$notes" \
  --argjson win "$(asset_json "$TAG/$setup")" --argjson zip "$zip_json" --argjson android "$android" \
  '{version: $v, tag: $tag, published: $pub, notes: $notes, windows: $win}
   + (if $zip == null then {} else {windows_zip: $zip} end)
   + (if $android == {} then {} else {android: $android} end)' > latest.json

rows=""
for f in "$TAG"/*; do
  n="$(basename "$f")"
  rows+="| [\`$n\`](https://github.com/$REL_REPO/releases/download/$TAG/$n) | $(awk "BEGIN{printf \"%.1f MB\", $(stat -c %s "$f")/1048576}") | \`$(sha256sum "$f" | cut -d' ' -f1)\` |"$'\n'
done
python3 - "$HERE/releases-repo-template/README.md" README.md "$VER" "${pub%%T*}" "$rows" <<'PY'
import sys
src, dst, ver, date, rows = sys.argv[1:6]
s = open(src, encoding="utf-8").read()
s = s.replace("{{VERSION}}", ver).replace("{{DATE}}", date).replace("{{FILES}}", rows.rstrip("\n"))
open(dst, "w", encoding="utf-8").write(s)
PY

echo "==> latest.json"; cat latest.json
git add -A
if git diff --cached --quiet; then echo "nothing changed"; exit 0; fi
git -c user.name="$GIT_NAME" -c user.email="$GIT_EMAIL" commit -q -m "VeePeeEn $VER"
if [ "$DRY_RUN" = 1 ]; then echo "DRY_RUN=1: not pushing ($repo)"; exit 0; fi
git "${cacert[@]}" "${git_auth[@]}" push -q origin main
echo "==> pushed $(git rev-parse --short HEAD) to $REL_REPO@main"

[ "$WAIT" = 1 ] || exit 0
echo "==> waiting for release $TAG (created by the releases repo workflow)"
for i in $(seq 1 60); do
  if r="$(gh_api "/repos/$REL_REPO/releases/tags/$TAG" 2>/dev/null)" && jq -e --arg n "$setup" '.assets[] | select(.name == $n and .state == "uploaded")' <<<"$r" >/dev/null; then
    echo "release: $(jq -r .html_url <<<"$r")"
    jq -r '.assets[] | "  \(.name)  \(.size)"' <<<"$r"
    exit 0
  fi
  sleep 10
done
echo "release $TAG did not appear with $setup within 10 minutes - check the Actions tab of $REL_REPO" >&2
exit 1
