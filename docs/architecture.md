# Architecture

```
            ┌──────────────────────────── shared Go core (core/) ────────────────────────────┐
            │ subs.go     fetch subscriptions (+ jsDelivr fallback)                           │
            │ parser.go   vless:// vmess:// trojan:// ss:// hy2:// tuic:// socks:// → outbound│
            │ tester.go   4-stage pipeline (TCP → real delay → exit IP → clean score)         │
            │ measure.go  latency probes and the data meter                                   │
            │ fraud.go    ip-api.com + ipapi.is + proxycheck.io → Clean score                 │
            │ singbox.go  sing-box config builders (test configs, live connection config)     │
            │ connect.go  the live connection (state, traffic, latency, exit IP)              │
            │ warp.go cleanip.go failover.go iran.go features.go   1.4.0 connectivity         │
            │ engine.go   Engine / Instance interfaces (how sing-box is run)                  │
            └─────────────┬───────────────────────────────────────────────┬───────────────────┘
                          │                                               │
          Windows (main module)                             Android (mobile/ module)
  app.go  ── Wails 2 bindings ──► frontend/dist         mobile/vpncore ── gomobile AAR ──► Kotlin/Compose
  Engine = sing-box.exe sidecar process                 Engine = sing-box linked in-process
  TUN via wintun (sing-box), admin rights               TUN fd from Android's VpnService
  OpenVPN section (ovpn/, app_ovpn.go)                  —
```

## One core, two engines

Everything that decides *what* to do lives in `core/` and is shared: parsing, testing, scoring, building sing-box configs, managing the connection. The only platform difference is *how* a sing-box config runs, hidden behind `core.Engine`:

- **Windows**: `core.SingBox` writes the config to a temp file and runs the official `sing-box.exe` (1.14.4) as a hidden child process. Child processes are tied to the app with a Windows job object and their PIDs are recorded, so orphans from a crash are killed on the next start.
- **Android**: `mobile/vpncore/engine.go` starts sing-box as a library inside the app process (`box.New`). The TUN file descriptor comes from the Kotlin `VpnService` through gomobile.

Both expose the same thing: `Check(config)`, `Start(config)` → an `Instance` with a clash-API port. The tester and the connector talk to sing-box only through that clash API (`/proxies/{tag}/delay`, `/traffic`, `PUT /proxies/{selector}`).

## UI ↔ core

- **Windows**: Wails binds the exported methods of `App` (`app.go`, `app_ovpn.go`, `updater.go`) to `window.go.main.App.*`. The frontend is plain HTML/CSS/JS in `frontend/dist` (no framework, no build step). The core pushes events (`progress`, `results`, `conn`, `log`, `cleanscan`, `warp`, …) with `runtime.EventsEmit`. Results are batched every ~150 ms so a 2,000-server test never floods the UI.
- **Android**: Kotlin calls one gomobile function `Call(method, jsonArgs) → json` plus `ConnectVPN`/`DisconnectVPN`. Events come back through an `EventSink` interface into `Core.kt`, which keeps the UI state in `StateFlow`s for Compose.

## Files in the data folder

| File | Contents |
|---|---|
| `settings.json` | All settings (`core.Settings`), versioned and migrated on upgrade |
| `subscriptions.json` | Subscription list with per-source stats |
| `results.json` | Last test's working servers (so the list survives a restart) |
| `warp.json` | WARP / WireGuard identity (private key stays on the device) |
| `cleanips.json` | Last clean-IP scan |
| `rules/` | Bundled Iran rule sets written out for sing-box |
| `runtime.json` | Crash recovery: whether the Windows system proxy must be restored |
| `work/` | Temporary sing-box configs (Windows) |
| `crash.log`, `crash-prev.log` | Android Go crash report, shown in Logs on the next launch |
