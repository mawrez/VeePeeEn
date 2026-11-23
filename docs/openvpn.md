# OpenVPN section (Windows)

A separate tab with its own list, sources, tester and connection. Only one connection type is active at a time.

- **Sources**: VPN Gate (official API, with a GitHub mirror fallback), VPNBook (server list and rotating password scraped from its site), and your own imported `.ovpn` files.
- **Tester**: one tiny OpenVPN handshake per server (`P_CONTROL_HARD_RESET_CLIENT_V2`; tls-auth / tls-crypt handled), ~120 bytes per server, 32 in flight, direct.
- **Connect**: the bundled official `openvpn.exe` 2.6.23, controlled through its management interface on localhost. First connect installs the Microsoft-signed tap-windows6 driver and a `VeePeeEn TAP` adapter. VPN Gate servers need AES-128-CBC and therefore TAP; servers with AES-GCM can use ovpn-dco (Settings).
- Downloaded configs are sanitized (scripts, plugins, management and log directives removed) because openvpn.exe runs elevated.

Source: `ovpn/`, `app_ovpn.go`; headless check: `cmd/ovpncheck`. The 1.4.0 connectivity features apply to the v2ray/xray section only.
