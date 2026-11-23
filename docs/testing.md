# The testing pipeline

A test turns ~2,000 raw links into a ranked list of working servers in a minute or two, using a few MB. It runs in stages, each one cheaper than the next and each one only seeing the survivors of the last (`core/tester.go`).

```
links ──► Stage 1: TCP ──► Stage 2: real delay ──► Stage 3: exit IP ──► Stage 4: clean score
2000        ~1 KB each        ~10 KB each             ~1 KB each             ~10 KB each
            ~600 alive        ~150 working            best 60                best 60
```

## Stage 1 · TCP pre-filter

For every distinct `host:port`, resolve the host with the **system resolver** and open a plain TCP connection (256 at once, 2.5 s timeout, up to two IPs per host). Servers sharing an endpoint share the result. Nothing is sent over the connection. Dead and blocked servers (usually the majority) are dropped for ~240 bytes each.

QUIC protocols (Hysteria2, TUIC) can't be TCP-probed, so for them stage 1 only checks that the host resolves.

## Stage 2 · Real proxied delay

Survivors are loaded into sing-box in batches (200 outbounds per process, 2 processes on Windows; smaller on phones). Each outbound gets its own local mixed inbound, so a normal HTTP client can talk through each server independently. Before starting, the batch is validated with `sing-box check`; any outbound sing-box rejects is removed and the rest retried, so one bad link never kills a batch.

For each server, ~24 at a time:

1. **Cold request**: `GET https://www.gstatic.com/generate_204` through the server. This includes the proxy handshake and TLS to Google.
2. **Warm requests** (default 2) on the same kept-alive connection. The best warm time is the server's **latency**. This is the same thing v2rayN's "real delay" shows, which is why the numbers are comparable.
3. Optional **confirm** request to `cp.cloudflare.com/generate_204` to drop servers that only answer one destination.

The table shows warm latency, with cold latency in the tooltip / detail view.

## Stage 3 · Exit info

For the best N working servers (default 60, configurable), one request to `https://www.cloudflare.com/cdn-cgi/trace` through the server gives the **exit IP** and country, followed by ip-api.com for ISP / ASN. Many free configs exit somewhere very different from where the server address suggests (CDN fronting), so the flag shown is always the exit country.

## Stage 4 · Clean score

The same N exit IPs are checked against three free reputation services, through the server itself:

| Source | Signal | Weight |
|---|---|---|
| ip-api.com | proxy / hosting flags | 1.0 |
| ipapi.is | VPN, proxy, Tor, abuser, datacenter flags (free key unlocks more) | 1.3 |
| proxycheck.io | risk 0–100, proxy yes/no (free key raises the daily limit) | 1.2 |

Each source gives 0–100; the weighted average is the **Clean score**: ≥70 *Clean*, 40–69 *Medium*, <40 *Dirty*. Sources that fail are left out of the average rather than counted as zero.

## Sorting and "best"

Results are sorted by latency. *Auto / Connect best* picks the fastest server rated Clean; if none is Clean, the fastest overall.

## Speed tests (never automatic)

Speed is the expensive part, so it only runs when asked: on one server, or on the top 10 / 20 / 30 / N. Before it starts the app shows the estimate (default sample 512 KB + ~20 KB overhead per server).

## Data usage

A data meter counts bytes on every probe connection (plus estimated TCP/TLS overhead) and the subscription downloads. Each run's total is shown when it finishes and logged per stage. A full test of ~2,000 links typically uses a few MB, most of it subscription downloads and stage 2.

## Per-subscription stats

After each test every source gets: links, parsed, TCP alive, working, success rate and clean / medium / dirty counts. The best three sources are shown above the server list.

## Clean IPs in tests (1.4.0)

When the clean-IP feature is on, Cloudflare-fronted configs are pointed at your clean edge IPs *before* stage 1, so every stage measures the route you'll actually use. See [connectivity.md](connectivity.md#clean-cloudflare-ips).
