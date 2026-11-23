# Android specifics

## Build

`mobile/` is a separate Go module so the Windows build never pulls in the Android dependencies. `gomobile bind` turns `mobile/vpncore` into an AAR (`com.veepeeen.gocore.vpncore`), which the Kotlin app links. sing-box is compiled in with the tags `with_gvisor, with_quic, with_utls, with_clash_api, with_wireguard`. Three APKs are produced: arm64-v8a (most phones), armeabi-v7a (old 32-bit phones), universal.

## Process model

Everything runs in the app process:

- **Tests** use an in-process sing-box with no TUN (`inprocEngine`), one instance per batch.
- **The connection** uses a second in-process sing-box whose TUN is the file descriptor from `VeePeeEnVpnService`. The service excludes VeePeeEn itself from the VPN, so the app's own tests, scans and WARP registration always go direct.
- `core.Connector` is the same code as on Windows, with `Android: true` (gVisor stack, no process rules, no interface auto-detection).

## Kotlin side

- `Core.kt`: the bridge. `Call(method, json)` for commands, an `EventSink` for events, UI state in `StateFlow`s.
- `VeePeeEnVpnService.kt`: foreground service, builds the TUN (all apps except VeePeeEn), keeps a status notification with speed and latency, stops when the connection ends.
- `ui/`: Jetpack Compose. `AppRoot` (header, status chip, floating nav), `ServersScreen` (power button, test stepper, speed tests, server list), `FeaturesSection` (connectivity settings), `OtherScreens` (subscriptions, settings, logs).

## Phone-friendly defaults

`mobileDefaults` lowers concurrency (TCP 128, batch 100). On 32-bit phones (`GOARCH=arm`) it goes further: TCP 64, batch 50, 16 tests in flight, one sing-box at a time, clean-IP scan 16 at a time.

## 32-bit phones and atomics

On 32-bit ARM, Go's 64-bit atomic operations panic unless the value is 8-byte aligned, and plain `int64` struct fields are not guaranteed to be. 1.3.2 fixed a crash in the real delay test caused by exactly this; all atomic counters now use `atomic.Int64` / `atomic.Int32`, which are always aligned. Rule for contributors: never use `atomic.AddInt64` on a struct field; use the typed atomics.

## Crash reports

A Go panic kills the whole app. `debug.SetCrashOutput` writes the report to `crash.log`; on the next launch it is shown in Logs ("The app crashed last time…") and kept as `crash-prev.log`.
