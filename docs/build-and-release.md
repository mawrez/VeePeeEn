# Building and releasing

Everything builds on GitHub Actions (`.github/workflows/`).

| Workflow | Runs on | Produces |
|---|---|---|
| `build.yml` | windows-latest | `VeePeeEn.exe` (Wails 2, Go), bundled `sing-box.exe` 1.14.4, OpenVPN 2.6.23 + tap-windows6 (SHA-256 pinned, signature checked), NSIS installer `VeePeeEn-<ver>-setup.exe`, portable `VeePeeEn-win64.zip` |
| `android.yml` | ubuntu-latest | gomobile AAR → Gradle → three signed APKs; runs the shared core tests and in-process sing-box config tests first |

## Version numbers

Bump all three together: `app.go` (`appVersion`), `wails.json` (`productVersion`), `android/app/build.gradle.kts` (`versionCode` / `versionName` defaults), plus `AppVersion` in `mobile/vpncore/app.go`. The Windows workflow refuses a tag that doesn't match `appVersion`.

## Cutting a release

```bash
git tag -a v1.4.0 -m "VeePeeEn 1.4.0" && git push origin v1.4.0
```

Both workflows attach their files to the GitHub release for that tag. Then, once CI is green:

```bash
GIT_NAME=... GIT_EMAIL=... bash scripts/publish-release.sh 1.4.0
```

This mirrors the release into the private releases repo (`latest.json`, files under `v<ver>/`, and a GitHub release created by that repo's workflow), which is what the in-app updater reads.

## The updater (Windows)

- Checks `latest.json` in the private releases repo through the GitHub API on startup and every 6 h (a few KB). Settings can turn it off. **It never downloads by itself.**
- When a newer version exists an *Update* pill appears. Only after you confirm, it downloads the installer (through the VPN when connected, resumable), verifies SHA-256, disconnects, runs it silently and restarts.
- Read access uses a fine-grained, read-only token stored as the Actions secret `UPDATE_TOKEN`; CI splits it into two XOR halves injected with `-ldflags`. Builds without the secret have the updater disabled.

Installer switches: `/S` silent, `/NORUN` don't start after a silent install, `/D=<dir>` install folder (default `%LOCALAPPDATA%\Programs\VeePeeEn`).

## Android signing

APKs are signed with the repository keystore (`android/keystore/`). Keep the same keystore forever, or phones will refuse to update over an existing install.

## Tests

- `go test ./core`: parser, settings, config builders, clean IP / WARP parsing.
- `go test -tags "<sing-box tags>" ./vpncore` in `mobile/`: sing-box accepts every config shape the app builds (including WARP + failover + Iran rules) and the selectors switch through the clash API.
- `VEEPEEEN_LIVE=N` runs the live pipeline against real subscriptions and connects through the best servers (with and without the 1.4.0 features).
