# Troubleshooting

Logs (sidebar → Logs on Windows, Logs tab on Android) record every stage with counts, timings and data used. Most answers are there.

| Symptom | Likely cause | What to do |
|---|---|---|
| "TUN mode needs administrator rights" | VeePeeEn isn't elevated | Restart it as administrator, or use Proxy mode |
| Almost nothing passes stage 1 | Your network blocks most server IPs, or the subscriptions didn't download | Check the Subscriptions page for errors and `via jsdelivr`; try again later; add sources |
| Many TCP-alive, few working | Servers reachable but filtered by DPI | Normal on filtered networks. Try clean IPs (helps CDN configs) |
| Connected but nothing loads | DoH blocked through this server | Turn Tunnel DNS off, or pick another server |
| Card says WARP was dropped | That server doesn't relay UDP | Pick another server; WARP works on most VLESS/VMess/Trojan servers |
| "WARP server could not be reached directly" | Cloudflare's API blocked on your network | Connect to any server, then press Set up again |
| Clean IP scan finds nothing | Cloudflare edge blocked or scan cancelled | Raise *IPs to probe*, or add IPs that work for you |
| Iranian site still goes through the VPN | Not in the bundled list | Add the domain to *Also bypass these domains* |
| Android app closed during a test | A crash | Reopen: Logs shows the crash report. Send it to the maintainer |
| Universal APK won't install | Storage, an older signature, or the installer | Use the APK for your phone's CPU (arm64-v8a or armeabi-v7a) |

Data folder: `%APPDATA%\VeePeeEn` (Windows). Deleting `results.json` clears the server list; deleting `settings.json` resets settings; deleting `warp.json` forgets the WARP account.
