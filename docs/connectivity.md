# Connectivity features (1.4.0)

Four opt-in features that make free servers more usable. They all **start switched off** and each has its own switch and settings in **Settings → Connectivity** (Windows: the *Clean exit · Cloudflare WARP* card; Android: the *Connectivity* section). Connection settings apply on the next connect; clean IPs apply from the next test.

The connection card shows what is active: `WARP`, `exit <ip>`, `clean IP <ip>`, `N backups · M switches`, `🇮🇷 direct`, plus a note when something changed automatically.

---

## Clean exit via Cloudflare WARP

**Problem.** Free servers' exit IPs are usually flagged as VPN/datacenter/abusive. Sites show captchas, block logins, or refuse service.

**Idea.** Chain a second tunnel inside the first one:

```
your device ──► free v2ray server ──► Cloudflare WARP ──► website
                (gets you out of        (gives you a clean,
                 the filtered network)   stable Cloudflare IP)
```

**How it is built.** The connection config gets a sing-box `wireguard` *endpoint* tagged `warp` whose `detour` is the `proxy` outbound. WireGuard packets to Cloudflare (`162.159.192.1:2408` by default) are therefore sent *through* the free server as UDP. Final traffic routes to an `exit` selector whose members are `warp` (default) and `proxy`. Because WARP's endpoint is reached from the server, Iran's blocking of WARP endpoints does not matter.

**The WARP account.**
- *Set up free WARP* generates an X25519 key pair on the device and registers the public key with Cloudflare's WARP API (`api.cloudflareclient.com`, ~5 KB). The answer contains the tunnel addresses, the peer key and the 3 "reserved" bytes (client id). Only this is stored in `warp.json`; the private key never leaves the device.
- If the API is blocked on your network, setup automatically retries through the current VeePeeEn connection, so: connect to any server first, then set up.
- *Import config* accepts any WireGuard `.conf` (wgcf, WARP+ generators, your own): `PrivateKey`, `Address`, `PublicKey`, `Endpoint`, `Reserved` are read.
- *WARP endpoint* lets you override the peer address (other WARP ports: 500, 1701, 4500).

**Fallback.** WARP needs a server that relays UDP. Many free VLESS/VMess/Trojan servers do (sing-box uses XUDP / UDP-over-TCP), some Shadowsocks servers don't. After connecting, the app sends up to 3 small requests through WARP (12 s each). WARP counts as working if any one answers, or if download traffic is already flowing. Only when nothing gets through and *If WARP fails on a server, stay connected without it* is on does it switch the `exit` selector to `proxy` through the clash API. The card then shows a note and a **Retry WARP** button, which switches back live and checks again. A slow latency measurement never drops WARP (1.4.0 did this, which cut working WARP connections a few seconds after connecting; fixed in 1.4.1).

**Reserved bytes.** Cloudflare's 3 client-id bytes are kept but not sent while chained: sing-box 1.14 mangles them on a proxy detour and Cloudflare then ignores the handshake, while handshakes without them are accepted.

**Tested.** WARP registration, a direct WARP tunnel, and WARP chained through local SOCKS5 and Shadowsocks relays were verified live (`trace` shows `warp=on`). Through real free servers from the default subscriptions (2026-11-23), WARP came up on 5 of 6 servers (Shadowsocks, Hysteria2, VLESS); the sixth could not carry WireGuard's UDP and VeePeeEn fell back to the plain server with a note. Expect some servers, especially ones without UDP relay, to fall back.

**Two fixes made this work:** the WireGuard "reserved" bytes are only sent when WARP is reached directly (sing-box 1.14 corrupts them through a proxy detour and Cloudflare drops the handshake), and the Android engine now reports a default network interface (without one, sing-box paused all UDP through proxy servers, which also affected QUIC and calls in 1.3.x).

**Costs.** One extra hop: typically +30–80 ms. A few bytes of WireGuard overhead per packet. MTU 1280 inside the tunnel.

**MASQUE (investigated 2026-11-23, not shipped).** sing-box has no MASQUE client; the open-source `usque` does. Tested from a server network: MASQUE over HTTP/3 (QUIC, UDP 443) connected and gave `warp=on`. MASQUE over HTTP/2 (TCP) — the variant that would avoid the UDP requirement — was refused by Cloudflare (`400`) for a fresh usque account, so it can't yet fix servers without UDP. Chaining MASQUE/HTTP3 through a v2ray server needs UDP just like WireGuard does.

---

## Clean Cloudflare IPs

**Problem.** Many free configs are VLESS/VMess/Trojan over WebSocket, gRPC or HTTPUpgrade behind Cloudflare's CDN. Any Cloudflare edge IP can carry them (the TLS SNI and HTTP Host header pick the site), but from a filtered network many edge IPs are blocked or slow, and the IP in the config is often a bad one.

**Scan** (`core/cleanip.go`). Only runs when you press *Scan*, after showing the data estimate.
1. Pick N random IPs from Cloudflare's published IPv4 ranges, at most one per /24, weighted by range size (default N = 200), plus your own IPs if you listed any.
2. For each, 32 at a time, directly from your network (never through the VPN): TCP connect to port 443 (1.8 s timeout), TLS handshake with SNI `speed.cloudflare.com`, then two `GET /cdn-cgi/trace` requests on the same connection.
3. An IP counts as working if both requests return 200. Its score is the second (warm) request time; the first (cold, incl. TCP + TLS) and the Cloudflare data center (`colo=`) are shown too.
4. The best 30 are saved to `cleanips.json`.

Data: at most ~7 KB per reachable IP, a few hundred bytes per dead one. 200 IPs ≈ 1.4 MB worst case.

**Use** (`PrepareCleanIPs`). With *Use clean IPs* on, before each test:
- every node rewritten by an earlier run is restored first (so switching the feature off fully undoes it);
- nodes with a CDN-capable transport (ws / grpc / httpupgrade) and a known site name (SNI, Host header, or a server domain) are resolved; those on Cloudflare IPs get `server` replaced with one of your clean IPs, round-robin over the best *Use the best* (default 5);
- the original domain is kept as TLS `server_name` and WebSocket `Host` / HTTPUpgrade `host`, so the CDN still routes to the right site.

Your own IPs are always used first. The original address is kept (`origServer`) and the connection card shows the edge IP in use.

---

## Auto-failover

**Problem.** Free servers die without warning.

**How it works** (`core/failover.go`).
- The live config includes the chosen server as `p0` and the best tested servers as `p1…pN` (*Backups*, default 5), behind a sing-box `selector` called `proxy`. All are in sing-box from the start, so switching needs no restart: the VPN interface stays up and only open connections are re-made.
- A watchdog checks the active server every *Check every* seconds (default 45) with the clash API delay test, **but only when no data has been downloaded in that interval**. Traffic flowing proves the server works, so an active connection costs nothing extra; an idle one costs ~1 small request per interval.
- Two failures in a row → all backups are measured at once and the selector switches to the fastest one that answers. The card updates (server name, `N switches`, a note) and Logs record it. If nothing answers it keeps checking every few seconds.
- If sing-box refuses one of the backup configs, the connection is made without backups rather than failing.

Backups are taken from your latest test results (best first, excluding the chosen server). Run a test first.

---

## Iran-direct routing

**Problem.** Sending Iranian sites through a foreign VPN wastes data, is slow, and many Iranian services (banks, government, shops) refuse foreign IPs.

**How it works** (`core/iran.go`).
- Two sing-box binary rule sets are bundled in the app (from [Chocolate4U/Iran-sing-box-rules](https://github.com/Chocolate4U/Iran-sing-box-rules)): `geosite-ir` (Iranian domains) and `geoip-ir` (Iranian IP ranges). They are written to the data folder and loaded locally, so connecting never waits on a download.
- Routing rules, placed right after the LAN/private rules: domain suffix `.ir` → direct; `geosite-ir` or `geoip-ir` → direct; your *Also bypass these domains* → direct (subdomains included).
- DNS for those domains goes to the system resolver, so you get the Iranian CDN answer instead of a foreign one.
- In TUN mode IP rules match all traffic; in proxy mode traffic to the local proxy port carries a domain, so the domain rules do the work.

The rule sets are refreshed whenever a new app version ships.
