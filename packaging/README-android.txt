VeePeeEn for Android 1.1.0
==========================

Mass-tests free v2ray/sing-box subscriptions and connects through the best server.
Same engine as the Windows app (sing-box 1.14.4, built into the app, no separate binary).

Which APK?
  VeePeeEn-android-arm64-v8a.apk    almost every phone from the last ~8 years (smallest download)
  VeePeeEn-android-armeabi-v7a.apk  old 32-bit phones
  VeePeeEn-android-universal.apk    works on both (bigger)

Install (sideload)
  1. Copy the APK to the phone (or download it there) and tap it.
  2. Android asks to allow installing from this source (Files / Chrome / Telegram...):
     Settings > "Install unknown apps" > allow for that app, then go back and tap Install.
     (Play Protect may warn that the app is unknown: choose "Install anyway".)
  3. Open VeePeeEn and allow notifications (the connection status lives in a notification).

First run
  1. Servers tab > "Test all": fetches the subscriptions (raw.githubusercontent.com falls back to
     the jsDelivr mirror automatically), TCP pre-filter, then real proxied delay
     (warm keep-alive latency, cold shown separately), then a deep check of the best 60
     (exit IP + country + clean/fraud score). Data used is shown while it runs.
  2. Tap "Connect (best server)" or tap any server. The first time Android shows the VPN
     permission dialog: tap OK.
  3. Disconnect from the app or from the notification's "Disconnect" button.

While connected
  - Every app except VeePeeEn itself goes through the VPN (TUN).
  - A local SOCKS5 + HTTP proxy also listens on 127.0.0.1:10809 (for apps that support a proxy).
  - Tunnel DNS (Settings): on = apps' DNS goes over the tunnel (DoH 1.1.1.1 via the proxy);
    off = the phone's own DNS. Server domains always use the phone's DNS.

Speed tests never run on their own. Use a server's "..." menu > "Test speed" or the
Top 10/20/30/N buttons; each server downloads 512 KB and you see the data estimate first.

Notes / limits
  - Protocols: VLESS (incl. REALITY/Vision), VMess, Trojan, Shadowsocks, Hysteria2, TUIC, SOCKS.
    XHTTP / SplitHTTP links are skipped (sing-box does not support them).
  - Only one VPN app can be active on Android at a time; if another app is set as
    "Always-on VPN" (Settings > Network > VPN), turn that off first.
  - Signed with VeePeeEn's own key; later builds install over this one as an update.
