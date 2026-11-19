package core

import (
	"context"
	"encoding/base64"
	"os"
	"testing"
)

var sampleLinks = map[string]string{
	"vless-reality-vision": "vless://bf000d23-0752-40b4-affe-68f7707a9661@1.2.3.4:443?encryption=none&flow=xtls-rprx-vision&security=reality&sni=www.apple.com&fp=chrome&pbk=SbVKOEMjK0sIlbwg4akyBg5mL5KZwwB-e-7S3ApaX0U&sid=6ba85179e30d4fc2&type=tcp#RealityVision",
	"vless-ws-tls-ed":      "vless://bf000d23-0752-40b4-affe-68f7707a9661@example.com:443?encryption=none&security=tls&sni=example.com&type=ws&host=example.com&path=%2Fws%3Fed%3D2048&fp=chrome&alpn=h2%2Chttp%2F1.1#WS",
	"vless-grpc":           "vless://bf000d23-0752-40b4-affe-68f7707a9661@example.com:443?security=tls&type=grpc&serviceName=gsvc&sni=example.com#gRPC",
	"vless-httpupgrade":    "vless://bf000d23-0752-40b4-affe-68f7707a9661@example.com:80?type=httpupgrade&path=%2Fhu&host=example.com#HU",
	"vless-amp-escaped":    "vless://bf000d23-0752-40b4-affe-68f7707a9661@5.6.7.8:443?security=reality&amp;encryption=none&amp;pbk=SbVKOEMjK0sIlbwg4akyBg5mL5KZwwB-e-7S3ApaX0U&amp;type=tcp&amp;sni=www.apple.com#amp",
	"ss-mislabeled-vless":  "ss://bf000d23-0752-40b4-affe-68f7707a9661@5.6.7.9:443?security=reality&encryption=none&pbk=SbVKOEMjK0sIlbwg4akyBg5mL5KZwwB-e-7S3ApaX0U&type=tcp&sni=www.apple.com#mis",
	"trojan-ws":            "trojan://secretpass@example.com:443?security=tls&type=ws&path=%2Ftr&host=example.com&sni=example.com#Trojan",
	"ss-sip002-b64":        "ss://" + base64.RawURLEncoding.EncodeToString([]byte("chacha20-ietf-poly1305:pass123")) + "@9.9.9.9:8388#SS",
	"ss-plain":             "ss://aes-256-gcm:pass123@9.9.9.9:8389#SSplain",
	"ss-2022":              "ss://2022-blake3-aes-256-gcm:" + "YctPZ6U7xPPcU%2Bgp3u%2B0tx%2FtRizJN9K8y%2BuKlW2qjlI%3D" + "@9.9.9.9:8390#SS2022",
	"ss-legacy":            "ss://" + base64.StdEncoding.EncodeToString([]byte("aes-128-gcm:pw@9.9.9.9:8391")) + "#legacy",
	"hy2":                  "hysteria2://authpass@hy.example.com:443/?sni=hy.example.com&insecure=1&obfs=salamander&obfs-password=ob#HY2",
	"hy2-porthop":          "hy2://authpass@hy.example.com:20000-30000/?sni=hy.example.com#HY2hop",
	"tuic":                 "tuic://bf000d23-0752-40b4-affe-68f7707a9661:pw@tu.example.com:443?congestion_control=bbr&alpn=h3&sni=tu.example.com&udp_relay_mode=native&allow_insecure=1#TUIC",
}

func vmessLink() string {
	j := `{"v":"2","ps":"VMess WS","add":"example.com","port":"443","id":"bf000d23-0752-40b4-affe-68f7707a9661","aid":"0","scy":"auto","net":"ws","type":"none","host":"example.com","path":"/vm","tls":"tls","sni":"example.com","fp":"chrome"}`
	return "vmess://" + base64.StdEncoding.EncodeToString([]byte(j))
}

func TestParseAll(t *testing.T) {
	links := map[string]string{"vmess-ws-tls": vmessLink()}
	for k, v := range sampleLinks {
		links[k] = v
	}
	var obs []map[string]any
	for name, l := range links {
		n, err := ParseLink(l)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		obs = append(obs, CloneOutbound(n, "t-"+name))
	}
	if _, err := ParseLink("vless://bf000d23-0752-40b4-affe-68f7707a9661@1.2.3.4:443?type=xhttp&security=tls"); err == nil {
		t.Errorf("xhttp should be unsupported")
	}
	// validate every generated outbound with the real sing-box binary
	bin := os.Getenv("SINGBOX")
	if bin == "" {
		t.Log("SINGBOX not set: skipping sing-box check")
		return
	}
	sb := &SingBox{Bin: bin, WorkDir: t.TempDir()}
	ports := make([]int, len(obs))
	for i := range ports {
		ports[i] = 20000 + i
	}
	for _, dns := range []bool{true, false} {
		if err := sb.Check(context.Background(), TestConfig(obs, 9090, "x", dns)); err != nil {
			t.Fatalf("sing-box check rejected test outbounds (tunnelDNS=%v): %v", dns, err)
		}
		if err := sb.Check(context.Background(), MultiInboundConfig(obs, ports, 9090, "x", dns)); err != nil {
			t.Fatalf("multi-inbound config rejected (tunnelDNS=%v): %v", dns, err)
		}
		for _, ob := range obs {
			for _, mode := range []string{"tun", "proxy"} {
				cfg := ConnectConfig(ob, ConnectOptions{Mode: mode, Port: 10809, APIPort: 9090, Secret: "s", TunnelDNS: dns, ServerIPs: []string{"1.2.3.4"}, SelfExe: []string{"VeePeeEn.exe", "sing-box.exe"}})
				if err := sb.Check(context.Background(), cfg); err != nil {
					t.Fatalf("%s connect config (tunnelDNS=%v, %v) rejected: %v", mode, dns, ob["type"], err)
				}
			}
		}
	}
	t.Logf("sing-box check OK for %d outbounds + tun/proxy/multi-inbound configs", len(obs))
}

func TestJsDelivr(t *testing.T) {
	cases := map[string]string{
		"https://raw.githubusercontent.com/iampedii/whitedns-sub/refs/heads/main/base64.txt":     "https://cdn.jsdelivr.net/gh/iampedii/whitedns-sub@main/base64.txt",
		"https://raw.githubusercontent.com/morpheusadam/v2ray-config/main/subs/bundles/iran.txt": "https://cdn.jsdelivr.net/gh/morpheusadam/v2ray-config@main/subs/bundles/iran.txt",
		"https://example.com/sub.txt": "",
	}
	for in, want := range cases {
		if got := JsDelivrMirror(in); got != want {
			t.Errorf("%s -> %s, want %s", in, got, want)
		}
	}
}

func TestDecodeSubscription(t *testing.T) {
	plain := "# comment\nvless://a@b:1\n\ntrojan://p@h:2\n"
	if got := DecodeSubscription([]byte(plain)); len(got) != 2 {
		t.Errorf("plain: %d", len(got))
	}
	b64 := base64.StdEncoding.EncodeToString([]byte(plain))
	if got := DecodeSubscription([]byte(b64)); len(got) != 2 {
		t.Errorf("b64: %d", len(got))
	}
}

func TestBadIndex(t *testing.T) {
	if i := BadOutboundIndex("FATAL[0000] initialize outbound[11]: bad key length"); i != 11 {
		t.Errorf("runtime form: %d", i)
	}
	if i := BadOutboundIndex("decode config at x.json: outbounds[3].transport: unknown transport type"); i != 3 {
		t.Errorf("decode form: %d", i)
	}
}

// A bad outbound inside a batch must be dropped while the rest survive.
func TestValidateDropsBad(t *testing.T) {
	bin := os.Getenv("SINGBOX")
	if bin == "" {
		t.Skip("SINGBOX not set")
	}
	tr := &Tester{SB: &SingBox{Bin: bin, WorkDir: t.TempDir()}}
	var items []tagged
	for i := 0; i < 20; i++ {
		n, _ := ParseLink(sampleLinks["trojan-ws"])
		tag := "n" + itoa(i)
		ob := CloneOutbound(n, tag)
		if i == 7 || i == 13 {
			ob["method"] = "bogus" // invalid field for trojan
			ob["type"] = "shadowsocks"
		}
		items = append(items, tagged{tag: tag, r: &Result{Node: *n}, ob: ob})
	}
	good, bad := tr.validate(context.Background(), items, 0)
	if len(good) != 18 || bad != 2 {
		t.Fatalf("got good=%d bad=%d", len(good), bad)
	}
}

func TestStripLeadingFlags(t *testing.T) {
	cases := map[string]string{
		"🇩🇪 Germany 1":    "Germany 1",
		"🇺🇸🇩🇪 | relay":    "relay",
		"🇳🇱-NL-Amsterdam": "NL-Amsterdam",
		"Germany 🇩🇪":      "Germany 🇩🇪",
		"🏴\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F London": "London",
		"🏳️‍🌈 pride":     "pride",
		"- plain - name": "- plain - name",
		"🇩🇪":             "",
		"  🇫🇷  Paris ":   "Paris",
	}
	for in, want := range cases {
		if got := StripLeadingFlags(in); got != want {
			t.Errorf("StripLeadingFlags(%q) = %q, want %q", in, got, want)
		}
	}
}
