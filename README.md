# VeePeeEn

A fast, data-friendly VPN client for **Windows** and **Android** that pulls free public v2ray subscriptions, mass-tests every server, checks how clean the survivors are, and connects you through the best one.
On Windows it also has a separate **OpenVPN** section with free VPN Gate / VPNBook servers.

Built on [sing-box](https://github.com/SagerNet/sing-box) 1.14.4 and (Windows OpenVPN section) the official [OpenVPN](https://openvpn.net/community/) 2.6.23.

## Features

- **Mass testing that stays smooth**: TCP pre-filter, then real proxied delay (warm keep-alive latency like v2rayN, cold shown too), ~24 servers in flight.
- **Deep check**: exit IP, country and a fraud/cleanliness score for the best N servers (default 60).
- **Whole-device VPN**: TUN on Windows, VpnService on Android, so every app is routed. No Proxifier needed.
- **Local proxy**: SOCKS5 + HTTP on `127.0.0.1:10809` while connected.
- **Data-conscious**: speed tests never run automatically. Test one server, or the top 10 / 20 / 30 / N, with a data estimate first.
- **Per-subscription stats** so you can see which sources actually work.
- **Censorship-aware**: `raw.githubusercontent.com` subscriptions fall back to jsDelivr automatically.
- **Tunnel DNS toggle**; server domains always resolve with system DNS.

### Connectivity features (1.4.0, all opt-in)

- **Clean exit via Cloudflare WARP**: server → WARP → internet, so sites see a clean Cloudflare IP. Free account set up in-app, or import a WireGuard / WARP+ config. Drops WARP live if a server can't carry it.
- **Clean Cloudflare IPs**: an on-demand scanner finds the Cloudflare edge IPs fastest from your network and uses them for CDN-fronted configs.
- **Auto-failover**: the best tested servers stay ready inside the connection; if yours dies it switches live, without dropping the VPN.
- **Iran-direct routing**: Iranian sites and IP ranges (bundled rule sets) plus your own domains bypass the VPN.

**Full documentation: [docs/](docs/README.md)** — architecture, the testing pipeline, connection and DNS, the connectivity features, Android internals, building and releasing, troubleshooting.

### OpenVPN section (Windows, 1.3.0+)

A separate tab (full view: **OpenVPN** in the sidebar; compact view: the **V2Ray / Xray | OpenVPN** switch) with its own list, sources, tester and connection. Only one connection type is active at a time: connecting OpenVPN stops sing-box/TUN and restores the system proxy, and connecting a v2ray server stops OpenVPN.

- **Sources** (Settings → OpenVPN, each toggleable, with per-source success stats):
  - **VPN Gate**: official API `https://www.vpngate.net/api/iphone/`; when blocked, the hourly GitHub mirror [GeorgeXie2333/vpngate-list-mirror](https://github.com/GeorgeXie2333/vpngate-list-mirror) via raw.githubusercontent and jsDelivr. Shows country, operator and VPN Gate's ping / speed / score / sessions.
  - **VPNBook**: 10 servers × TCP 443/80 + UDP 53/25000. The rotating shared password and server list are scraped from `vpnbook.com/freevpn/openvpn`; one `.ovpn` is downloaded from its `/api/openvpn` endpoint and the 40 profiles are generated locally (all share the same CA/cert/key).
  - **Imported**: your own `.ovpn` files (referenced `ca`/`cert`/`key`/`tls-auth`/`tls-crypt` files are embedded; a login is asked for when needed).
  - FreeOpenVPN and similar sites were skipped: no machine-readable list and captcha-protected passwords.
- **Tester**: one tiny OpenVPN handshake per server (`P_CONTROL_HARD_RESET_CLIENT_V2` over UDP, or TCP-framed after a TCP connect; tls-auth and tls-crypt profiles are wrapped correctly), 32 in flight, direct, ~120 bytes per server. No automatic speed or data tests. Sort and filters are shared between full and compact views.
- **Connect**: bundled official `openvpn.exe` 2.6.23 with the management interface on localhost (state, traffic, clean SIGTERM on disconnect, killed with the app). First connect installs the Microsoft-signed **tap-windows6** 9.27 driver and creates a `VeePeeEn TAP` adapter (`pnputil` + `tapctl`). VPN Gate's SoftEther servers only do AES-128-CBC, so they always use TAP (`data-ciphers … :AES-128-CBC` + `data-ciphers-fallback`, `tls-cipher DEFAULT:@SECLEVEL=0`); Settings can switch servers with AES-GCM (e.g. VPNBook) to **ovpn-dco**. The wintun driver is not used: OpenVPN 2.6 needs a pre-created wintun adapter and the 2.6.23 MSI no longer ships it, while sing-box's wintun adapters are created per session. Tunnel DNS on = DNS through the tunnel + `block-outside-dns`; off = system DNS. Exit IP shown after connect; "Check clean" runs the cleanliness check on demand. Downloaded configs are sanitized (scripts, plugins, management, log, etc. are stripped) because openvpn.exe runs elevated.
- Needs administrator rights (VeePeeEn already asks for them at start).
- The Android app does not have the OpenVPN section.

Supported: VLESS (incl. REALITY / Vision), VMess, Trojan, Shadowsocks, Hysteria2, TUIC, SOCKS. XHTTP / SplitHTTP is skipped (not supported by sing-box).

## Download

Grab the latest build from [Releases](../../releases).

| Platform | File |
|---|---|
| Windows 10/11 x64 | `VeePeeEn-<ver>-setup.exe` (installer, auto-updates) or `VeePeeEn-win64.zip` (portable; run `VeePeeEn.exe` as admin) |
| Android, most phones | `VeePeeEn-android-arm64-v8a.apk` |
| Android, old 32-bit | `VeePeeEn-android-armeabi-v7a.apk` |
| Android, not sure | `VeePeeEn-android-universal.apk` |

Android: allow "Install unknown apps" for your browser or file manager, then accept the VPN permission on first connect.

## Project layout

| Path | What |
|---|---|
| `core/` | Shared Go core: link parsing, subscriptions, tester, fraud check, sing-box config |
| `ovpn/` | Windows OpenVPN section: VPN Gate / VPNBook sources, handshake prober, openvpn.exe runner, TAP/DCO adapter setup (not used by Android) |
| `cmd/ovpncheck/` | Headless OpenVPN check: fetch + probe + optional tunnel (CI runs it informatively) |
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
git tag -a v1.3.0 -m "VeePeeEn 1.3.0" && git push origin v1.3.0
```

Both workflows build and attach their files to the release for that tag: the Windows workflow
attaches `VeePeeEn-<ver>-setup.exe` (NSIS installer, `build/windows/installer/project.nsi`) and
`VeePeeEn-win64.zip`; the Android workflow attaches the APKs.

The Windows workflow downloads the official OpenVPN MSI (SHA-256 pinned, Authenticode checked,
extracted with `msiexec /a`) and the tap-windows6 driver package (SHA-256 pinned) into `openvpn/`,
which the installer and the zip ship next to `VeePeeEn.exe`. Android's `versionName` default is
kept in step (`android/app/build.gradle.kts`).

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
- Publish after the tag's CI finished: `scripts/publish-release.sh 1.3.0`. The releases repo's
  workflow (`releases-repo-template/.github/workflows/release.yml`) then creates release `v1.3.0`.

Installer switches: `/S` silent, `/NORUN` don't start VeePeeEn after a silent install,
`/D=<dir>` install folder (default `%LOCALAPPDATA%\Programs\VeePeeEn`).

## Disclaimer

VeePeeEn uses free public servers run by third parties. Treat them as untrusted: prefer HTTPS everywhere and don't log into sensitive accounts through servers with poor cleanliness scores.
