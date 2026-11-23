# VeePeeEn documentation

VeePeeEn is a VPN client for Windows and Android built around one idea: free public v2ray/xray servers are plentiful but mostly dead, slow or dirty, so the app's job is to **find the few good ones fast, without burning your data, and keep you connected through them**.

| Document | What it explains |
|---|---|
| [Architecture](architecture.md) | The pieces (Go core, sing-box, Wails UI, Android app) and how data flows between them |
| [Subscriptions and parsing](subscriptions.md) | Where servers come from, censorship fallbacks, how links become sing-box outbounds |
| [The testing pipeline](testing.md) | The four test stages, how latency is measured, the clean score, data usage |
| [Connecting](connection.md) | TUN vs proxy mode, DNS, the local proxy, crash safety |
| [Connectivity features](connectivity.md) | WARP chaining, clean Cloudflare IPs, auto-failover, Iran-direct routing (1.4.0) |
| [Android specifics](android.md) | gomobile core, in-process sing-box, VpnService, 32-bit phones |
| [OpenVPN section](openvpn.md) | The Windows-only OpenVPN tab |
| [Building and releasing](build-and-release.md) | CI, signing, the private update channel, cutting a release |
| [Troubleshooting](troubleshooting.md) | Common problems and what the logs mean |

All of the app's settings live in one JSON file (`settings.json`) in the data folder:
`%APPDATA%\VeePeeEn` on Windows, the app's private storage on Android. Settings → *Open data folder* opens it on Windows.
