package core

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestSampleCloudflareIPs(t *testing.T) {
	ips := sampleCloudflareIPs(300)
	if len(ips) < 250 {
		t.Fatalf("only %d ips", len(ips))
	}
	for _, ip := range ips {
		if !IsCloudflareIP(ip) {
			t.Fatalf("%s not in cloudflare ranges", ip)
		}
	}
}

func TestParseWireGuardConf(t *testing.T) {
	conf := `[Interface]
PrivateKey = SHVqHEGI7k2+OQ/oWMmWY2EQObbRQjRBdDPimh0h1WY=
Address = 172.16.0.2/32, 2606:4700:110:8a36:df92:102a:9602:fa18/128
DNS = 1.1.1.1
[Peer]
PublicKey = bmXOC+F1FxEMF9dyiK2H5/1SUtzH0JuVo51h2wPfgyo=
AllowedIPs = 0.0.0.0/0, ::/0
Endpoint = engage.cloudflareclient.com:2408
Reserved = 1, 2, 3
`
	a, err := ParseWireGuardConf(conf)
	if err != nil {
		t.Fatal(err)
	}
	if a.AddrV4 != "172.16.0.2" || a.AddrV6 == "" || len(a.Reserved) != 3 || a.Endpoint == "" {
		t.Fatalf("bad parse: %+v", a)
	}
}

func TestConnectConfigFeatures(t *testing.T) {
	ob := map[string]any{"type": "vless", "server": "1.2.3.4", "server_port": 443, "uuid": "bf000d23-0752-40b4-affe-68f7707a9661"}
	b := map[string]any{"type": "trojan", "server": "5.6.7.8", "server_port": 443, "password": "x"}
	acc := &WarpAccount{PrivateKey: "SHVqHEGI7k2+OQ/oWMmWY2EQObbRQjRBdDPimh0h1WY=", PeerPublic: warpPeerPublic, AddrV4: "172.16.0.2", Reserved: []int{1, 2, 3}}
	cfg := ConnectConfig(ob, ConnectOptions{Mode: "tun", TunnelDNS: true, Backups: []map[string]any{b}, Warp: acc, IranDirect: true, RuleDir: "/tmp/r", DirectDomains: []string{"example.com"}, APIPort: 1, Secret: "s"})
	js, _ := json.Marshal(cfg)
	s := string(js)
	for _, want := range []string{`"tag":"exit"`, `"type":"selector"`, `"tag":"p1"`, `"detour":"proxy"`, `geosite-ir.srs`, `"final":"exit"`, `"server":"local"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %s in %s", want, s)
		}
	}
	plain := ConnectConfig(ob, ConnectOptions{Mode: "proxy", APIPort: 1})
	js, _ = json.Marshal(plain)
	if strings.Contains(string(js), "selector") || strings.Contains(string(js), "endpoints") {
		t.Fatalf("plain config changed: %s", js)
	}
}

func TestPrepareCleanIPs(t *testing.T) {
	n := &Node{Server: "104.16.1.1", Port: 443, Outbound: map[string]any{
		"type": "vless", "server": "104.16.1.1", "server_port": 443,
		"tls":       map[string]any{"enabled": true, "server_name": "a.example.com"},
		"transport": map[string]any{"type": "ws", "path": "/"},
	}}
	other := &Node{Server: "9.9.9.9", Port: 443, Outbound: map[string]any{"type": "vless", "server": "9.9.9.9"}}
	nodes := []*Node{n, other}
	if got := PrepareCleanIPs(context.Background(), nodes, []string{"172.64.1.1"}, nil); got != 1 {
		t.Fatalf("used %d", got)
	}
	if n.Server != "172.64.1.1" || n.OrigServer != "104.16.1.1" || n.Outbound["server"] != "172.64.1.1" {
		t.Fatalf("not rewritten: %+v", n)
	}
	h := n.Outbound["transport"].(map[string]any)["headers"].(map[string]any)["Host"]
	if h != "a.example.com" {
		t.Fatalf("host %v", h)
	}
	PrepareCleanIPs(context.Background(), nodes, nil, nil)
	if n.Server != "104.16.1.1" || n.OrigServer != "" {
		t.Fatalf("not restored: %+v", n)
	}
}

func TestParseLists(t *testing.T) {
	if d := ParseDomainList("https://Digikala.com/x, *.snapp.ir\nbad"); len(d) != 2 || d[0] != "digikala.com" || d[1] != "snapp.ir" {
		t.Fatalf("%v", d)
	}
	if ips := ParseIPList("1.1.1.1, x 104.16.0.1"); len(ips) != 2 {
		t.Fatalf("%v", ips)
	}
}
