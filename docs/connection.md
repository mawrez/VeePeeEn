# Connecting

A connection is one sing-box instance built by `core.ConnectConfig` and supervised by `core.Connector` (`core/connect.go`).

## Modes

| | TUN (default) | Proxy only |
|---|---|---|
| What is routed | every app on the device | only apps that use the local proxy (or the Windows system proxy, if enabled) |
| Windows | sing-box creates a wintun adapter `VeePeeEn`, `auto_route` + `strict_route`; needs administrator rights | no admin needed |
| Android | always TUN, through `VpnService` (VeePeeEn itself is excluded) | — |

In both modes a **mixed SOCKS5 + HTTP proxy** listens on `127.0.0.1:10809` (port configurable; *Allow LAN* listens on `0.0.0.0`). Traffic sent to that port always goes through the VPN.

## Routing rules (in order)

1. sniff the protocol / domain
2. DNS queries → handled by sing-box (when in-app DNS is active)
3. private / LAN addresses → direct
4. the proxy server's own IP(s) → direct (so the tunnel never loops into itself)
5. *Iran direct* rules, if enabled ([connectivity.md](connectivity.md#iran-direct-routing))
6. anything from the local proxy port → VPN
7. Windows TUN: VeePeeEn's own processes (`VeePeeEn.exe`, the `sing-box.exe` test sidecars) → direct, so tests made while connected measure the real direct path
8. everything else → VPN

"VPN" is the `proxy` outbound, or `exit` when WARP chaining is on.

## DNS

Two separate questions:

- **Server domains** (the proxy server's own hostname) are always resolved with the **system resolver**, never through the tunnel. This is what makes connecting work at all when DoH endpoints are blocked.
- **Your apps' DNS** depends on *Tunnel DNS*:
  - **On** (default): sing-box answers DNS itself, using DNS-over-HTTPS to `1.1.1.1` (configurable) carried through the proxy. No leak to your ISP and no poisoned answers. In TUN mode queries to any DNS server are hijacked into this.
  - **Off**: no DoH. In TUN mode queries that reach the adapter are relayed to the system resolver directly; in proxy mode there is no DNS block at all. Faster to set up, but visible to your ISP and subject to filtering.

With *Iran direct* on, Iranian domains are always resolved by the system resolver so you get Iranian CDN answers.

## After connecting

- **Latency** is measured once through the live connection (cold + warm, same method as the tester).
- **Exit IP** and country come from Cloudflare's trace page (~1 KB). With WARP on this shows the Cloudflare address.
- **Traffic** (up/down per second and totals) streams from sing-box's clash API.
- If sing-box exits unexpectedly the app disconnects cleanly and shows the last log lines.

## Crash safety (Windows)

If *Set Windows system proxy* is on, the previous proxy settings are saved to `runtime.json` before changing them and restored on disconnect, on exit, and on the next start after a crash. Orphaned `sing-box.exe` processes from a crash are killed at startup.
