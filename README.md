# VeePeeEn

A fast, data-friendly VPN client for **Windows** and **Android** that pulls free public v2ray subscriptions, mass-tests every server, checks how clean the survivors are, and connects you through the best one.

Built on [sing-box](https://github.com/SagerNet/sing-box) 1.14.4.

## Features

- **Mass testing that stays smooth**: TCP pre-filter, then real proxied delay (warm keep-alive latency like v2rayN, cold shown too), ~24 servers in flight.
- **Deep check**: exit IP, country and a fraud/cleanliness score for the best N servers (default 60).
- **Whole-device VPN**: TUN on Windows, VpnService on Android, so every app is routed. No Proxifier needed.
- **Local proxy**: SOCKS5 + HTTP on `127.0.0.1:10809` while connected.
- **Data-conscious**: speed tests never run automatically. Test one server, or the top 10 / 20 / 30 / N, with a data estimate first.
- **Per-subscription stats** so you can see which sources actually work.
- **Censorship-aware**: `raw.githubusercontent.com` subscriptions fall back to jsDelivr automatically.
- **Tunnel DNS toggle**; server domains always resolve with system DNS.

Supported: VLESS (incl. REALITY / Vision), VMess, Trojan, Shadowsocks, Hysteria2, TUIC, SOCKS. XHTTP / SplitHTTP is skipped (not supported by sing-box).

## Download

Grab the latest build from [Releases](../../releases).

| Platform | File |
|---|---|
| Windows 10/11 x64 | `VeePeeEn-win64.zip` (run `VeePeeEn.exe` as admin for TUN) |
| Android, most phones | `VeePeeEn-android-arm64-v8a.apk` |
| Android, old 32-bit | `VeePeeEn-android-armeabi-v7a.apk` |
| Android, not sure | `VeePeeEn-android-universal.apk` |

Android: allow "Install unknown apps" for your browser or file manager, then accept the VPN permission on first connect.

## Project layout

| Path | What |
|---|---|
| `core/` | Shared Go core: link parsing, subscriptions, tester, fraud check, sing-box config |
| `app.go`, `main.go`, `frontend/` | Windows app (Wails 2) |
| `mobile/vpncore/` | gomobile library: core + in-process sing-box for Android |
| `android/` | Android app (Kotlin, Jetpack Compose) |
| `cmd/headless/` | Headless test harness |
| `.github/workflows/` | CI builds; pushing a `v*` tag publishes a release |
| `build/windows/installer/` | NSIS installer script |
| `scripts/publish-release.sh`, `releases-repo-template/` | Release channel publishing |

## Building

Everything builds on GitHub Actions. To cut a release, bump the version (`app.go` `appVersion`,
`wails.json` `productVersion`) and push a tag:

```bash
git tag v1.2.0 && git push origin v1.2.0
```

Both workflows build and attach their files to the release for that tag: the Windows workflow
attaches `VeePeeEn-<ver>-setup.exe` (NSIS installer, `build/windows/installer/project.nsi`) and
`VeePeeEn-win64.zip`; the Android workflow attaches the APKs.

## Updates (Windows)

Releases are mirrored to the private repo `mawrez/VeePeeEn-releases` (`latest.json` + files under
`v<ver>/` + a GitHub release). The app checks `latest.json` through the GitHub API on startup and
every 6 h (a few KB; Settings → Updates can turn it off), shows an **Update** pill when a newer
version exists, and only after the user confirms downloads the setup.exe (through the VPN proxy
when connected, resumable, SHA-256 verified), disconnects, runs it with `/S` and quits; the
installer relaunches VeePeeEn.

- Read access uses a fine-grained token (Contents: read, only `VeePeeEn-releases`) stored as the
  Actions secret `UPDATE_TOKEN`; CI XOR-splits it into `-ldflags -X main.updTokA/updTokB`.
  Builds without the secret have the updater disabled.
- Publish after the tag's CI finished: `scripts/publish-release.sh 1.2.0`. The releases repo's
  workflow (`releases-repo-template/.github/workflows/release.yml`) then creates release `v1.2.0`.

Installer switches: `/S` silent, `/NORUN` don't start VeePeeEn after a silent install,
`/D=<dir>` install folder (default `%LOCALAPPDATA%\Programs\VeePeeEn`).

## Disclaimer

VeePeeEn uses free public servers run by third parties. Treat them as untrusted: prefer HTTPS everywhere and don't log into sensitive accounts through servers with poor cleanliness scores.
