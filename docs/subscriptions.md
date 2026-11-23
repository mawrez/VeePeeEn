# Subscriptions and parsing

## Sources

The default list (`core/subs.go`, `DefaultSubscriptions`) is a set of public aggregator feeds on GitHub, including the required `iampedii/whitedns-sub` feed. Two very large lists ship disabled because they mostly add duplicates. Users can add any URL, toggle sources, and restore the defaults.

Each test fetches every enabled source in parallel. A subscription may be plain text (one link per line) or base64; both are detected.

## Getting past blocking

`raw.githubusercontent.com` is often blocked or throttled in Iran. For GitHub raw URLs the fetcher tries, in order:

1. the original URL, direct
2. the original URL through the live VeePeeEn connection, if one is up
3. the same file through jsDelivr (`cdn.jsdelivr.net/gh/owner/repo@branch/path`), direct
4. jsDelivr through the live connection

The source list shows which route worked (`via jsdelivr`, etc.).

## Parsing

`core/parser.go` turns each link into a sing-box outbound map:

| Scheme | Notes |
|---|---|
| `vless://` | TLS, REALITY (public key + short id), Vision flow, ws / grpc / httpupgrade / http transports |
| `vmess://` | base64 JSON (v2rayN format) and the URL form |
| `trojan://` | TLS + transports |
| `ss://` | SIP002 and legacy base64 forms, plugin-free |
| `hysteria2://`, `hy2://` | QUIC based |
| `tuic://` | QUIC based |
| `socks://` | plain SOCKS5 |

XHTTP / SplitHTTP links are skipped because sing-box does not implement them. Unsupported links are counted by reason and shown in Logs.

Duplicates (same protocol, server, port, credentials and transport) are merged; the server remembers every subscription it came from, which is how the per-source success stats are computed. Leading flag emojis in names are stripped (the app draws its own flag from the exit country).
