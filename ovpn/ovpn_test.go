package ovpn

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

const vgConfig = `###############################################################################
# OpenVPN 2.0 Sample Configuration File
###############################################################################
dev tun
proto tcp
remote 219.100.37.176 443
;http-proxy-retry
cipher AES-128-CBC
data-ciphers AES-128-CBC
auth SHA1
resolv-retry infinite
nobind
persist-key
persist-tun
client
verb 3
<ca>
-----BEGIN CERTIFICATE-----
MIIFazCCA1OgAwIBAgIRAIIQz7DSQONZRGPgu2OCiwAwDQYJKoZIhvcNAQELBQAw
-----END CERTIFICATE-----
</ca>
<cert>
-----BEGIN CERTIFICATE-----
MIICxjCCAa4CAQAwDQYJKoZIhvcNAQEFBQAwKTEaMBgGA1UEAxMRVlBOR2F0ZUNs
-----END CERTIFICATE-----
</cert>
<key>
-----BEGIN RSA PRIVATE KEY-----
MIIEpAIBAAKCAQEA5h2lgQQYUjwoKYJbzVZA5VcIGd5otPc/qZRMt0KItCFA0s9R
-----END RSA PRIVATE KEY-----
</key>
`

func vgCSV(cfgs ...string) []byte {
	var b strings.Builder
	b.WriteString("*vpn_servers\r\n")
	b.WriteString("#HostName,IP,Score,Ping,Speed,CountryLong,CountryShort,NumVpnSessions,Uptime,TotalUsers,TotalTraffic,LogType,Operator,Message,OpenVPN_ConfigData_Base64\r\n")
	for i, c := range cfgs {
		host := []string{"public-vpn-259", "vpn123456789"}[i%2]
		b.WriteString(host + ",219.100.37.176,2800009,24,193201456,Japan,JP,148,2435773457,16420841,998659606608346,2weeks,Daiyuu Nobori_ Japan. Academic Use Only.,," + base64.StdEncoding.EncodeToString([]byte(c)) + "\r\n")
	}
	b.WriteString("*\r\n")
	return []byte(b.String())
}

func TestParseVPNGateCSV(t *testing.T) {
	udp := strings.Replace(strings.Replace(vgConfig, "proto tcp", "proto udp", 1), "remote 219.100.37.176 443", "remote 219.100.37.176 1195", 1)
	ps, err := ParseVPNGateCSV(vgCSV(vgConfig, udp))
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 2 {
		t.Fatalf("want 2 profiles, got %d", len(ps))
	}
	p := ps[0]
	if p.Source != "vpngate" || p.CC != "JP" || p.Country != "Japan" || p.Proto != "tcp" || p.Port != 443 || p.Host != "219.100.37.176" {
		t.Fatalf("bad profile: %+v", p.View())
	}
	if p.UpPing != 24 || p.UpSpeed != 193201456 || p.UpSessions != 148 || p.UpScore != 2800009 {
		t.Fatalf("bad upstream metrics: %+v", p.View())
	}
	if p.Operator != "Daiyuu Nobori, Japan. Academic Use Only." {
		t.Fatalf("operator %q", p.Operator)
	}
	if ps[1].Proto != "udp" || ps[1].Port != 1195 {
		t.Fatalf("udp profile wrong: %+v", ps[1].View())
	}
	if p.Cipher != "AES-128-CBC" {
		t.Fatalf("cipher %q", p.Cipher)
	}
	if _, err := ParseVPNGateCSV([]byte("<html>blocked</html>")); err == nil {
		t.Fatal("expected error for a non-CSV body")
	}
}

func TestParseInfoAndLegacyCipher(t *testing.T) {
	in, err := ParseInfo(vgConfig)
	if err != nil {
		t.Fatal(err)
	}
	if len(in.Remotes) != 1 || in.Remotes[0] != (Remote{"219.100.37.176", 443, "tcp"}) {
		t.Fatalf("remotes %+v", in.Remotes)
	}
	if in.LegacyCipher() != "AES-128-CBC" || in.Auth != "SHA1" || in.AuthUserPass {
		t.Fatalf("info %+v", in)
	}
	if PickDriver("dco", in) != "tap-windows6" {
		t.Fatal("CBC server must use tap-windows6")
	}
	in2, _ := ParseInfo("client\nremote a.example 1194 udp\nremote b.example 443 tcp-client\ndata-ciphers AES-256-GCM:AES-128-GCM\nauth-user-pass\n")
	if len(in2.Remotes) != 2 || in2.Remotes[1].Proto != "tcp" || in2.LegacyCipher() != "" || !in2.AuthUserPass {
		t.Fatalf("info2 %+v", in2)
	}
	if PickDriver("dco", in2) != "ovpn-dco" || PickDriver("auto", in2) != "tap-windows6" {
		t.Fatal("driver pick")
	}
	ps, err := NewProfiles("imported", "my", "client\nremote a.example 1194 udp\nremote b.example 443 tcp-client\n<auth-user-pass>\nbob\nsecret\n</auth-user-pass>\n")
	if err != nil || len(ps) != 2 || !ps[0].HasCreds || ps[0].User != "bob" || ps[0].Pass != "secret" {
		t.Fatalf("profiles %+v err %v", ps, err)
	}
}

func TestBuildConfigSanitizes(t *testing.T) {
	cfg := vgConfig + "\nscript-security 2\nup /bin/evil.sh\nplugin evil.dll\nmanagement 0.0.0.0 7505\nlog C:/x.log\nauth-user-pass creds.txt\n"
	p := &Profile{ID: "x", Source: "vpngate", Host: "219.100.37.176", Port: 443, Proto: "tcp", Config: cfg, NeedsAuth: true, User: "vpn", Pass: "vpn"}
	in, _ := ParseInfo(cfg)
	out := BuildConfig(p, in, ConnectOptions{Driver: "tap-windows6", DevNode: "VeePeeEn TAP", TunnelDNS: true, RemoteDNS: "1.1.1.1",
		LegacyTLS: true, MgmtPort: 12345, MgmtPwFile: `C:\Users\علی\AppData\Roaming\VeePeeEn\ovpn\mgmt.pw`, AuthFile: `C:\x\auth.txt`, Windows: true})
	for _, bad := range []string{"script-security", "\nup ", "plugin", "0.0.0.0 7505", "\nlog ", "creds.txt", "persist-tun", "resolv-retry infinite", "\ncipher "} {
		if strings.Contains(out, bad) {
			t.Fatalf("config still contains %q:\n%s", bad, out)
		}
	}
	for _, want := range []string{"remote 219.100.37.176 443 tcp", "proto tcp-client", "dev tun", "windows-driver tap-windows6", `dev-node "VeePeeEn TAP"`,
		"data-ciphers AES-256-GCM:AES-128-GCM:CHACHA20-POLY1305:AES-128-CBC", "data-ciphers-fallback AES-128-CBC",
		`tls-cipher "DEFAULT:@SECLEVEL=0"`, `auth-user-pass "C:\\x\\auth.txt"`, "block-outside-dns", "dhcp-option DNS 1.1.1.1",
		"redirect-gateway def1", `management 127.0.0.1 12345 "C:\\Users\\علی\\AppData\\Roaming\\VeePeeEn\\ovpn\\mgmt.pw"`, "<ca>", "</key>"} {
		if !strings.Contains(out, want) {
			t.Fatalf("config misses %q:\n%s", want, out)
		}
	}
	out2 := BuildConfig(p, in, ConnectOptions{TunnelDNS: false})
	if !strings.Contains(out2, `pull-filter ignore "dhcp-option DNS"`) || strings.Contains(out2, "block-outside-dns\n") && !strings.Contains(out2, `"block-outside-dns"`) {
		t.Fatalf("tunnel DNS off not applied:\n%s", out2)
	}
}

const vbPageSnippet = `<div><span class="block text-sm font-semibold text-gray-900">US Server 1</span><span class="text-xs text-gray-500">us16.vpnbook.com</span></div>
<code class="font-mono text-lg font-semibold text-gray-900">ztene8z</code>
self.__next_f.push([1,"{\"id\":\"us16\",\"hostname\":\"us16.vpnbook.com\",\"ipAddress\":\"147.135.15.16\"},{\"id\":\"de20\",\"hostname\":\"de20.vpnbook.com\",\"ipAddress\":\"51.75.145.20\"}"])
<p class="mt-2">Username: vpnbook. Password: ztene8z. The same login works on every OpenVPN and PPTP server.</p>`

const vbTemplate = "client\ndev tun2\nproto udp\nremote us16.vpnbook.com 25000\nresolv-retry infinite\nnobind\nauth-user-pass\ncipher AES-256-GCM\nauth SHA256\ndata-ciphers AES-256-GCM:AES-128-GCM\nredirect-gateway\n<ca>\n-----BEGIN CERTIFICATE-----\nMIID\n-----END CERTIFICATE-----\n</ca>\n"

func TestVPNBook(t *testing.T) {
	pass, srv, err := ParseVPNBookPage(vbPageSnippet)
	if err != nil || pass != "ztene8z" || len(srv) != 2 || srv[1] != [2]string{"de20.vpnbook.com", "51.75.145.20"} {
		t.Fatalf("pass=%q srv=%v err=%v", pass, srv, err)
	}
	if _, _, err := ParseVPNBookPage("<html>nothing</html>"); err == nil {
		t.Fatal("expected an error without a password")
	}
	d := &VPNBookData{Password: pass, Template: vbTemplate}
	for _, s := range srv {
		d.Servers = append(d.Servers, struct {
			Host string `json:"host"`
			IP   string `json:"ip"`
		}{s[0], s[1]})
	}
	ps := VPNBookProfiles(d)
	if len(ps) != 8 {
		t.Fatalf("want 2 servers x 4 protocols, got %d", len(ps))
	}
	seen := map[string]bool{}
	for _, p := range ps {
		in, err := ParseInfo(p.Config)
		if err != nil {
			t.Fatal(err)
		}
		r := in.Remotes[0]
		if r.Host != p.Host || r.Port != p.Port || r.Proto != p.Proto || !p.HasCreds || p.User != "vpnbook" || p.Pass != "ztene8z" {
			t.Fatalf("profile/config mismatch: %+v vs %+v", p.View(), r)
		}
		if !strings.Contains(p.Config, "dev tun\n") {
			t.Fatal("dev not normalized")
		}
		seen[p.ID] = true
	}
	if len(seen) != 8 || ps[0].CC != "US" || ps[4].CC != "DE" {
		t.Fatalf("ids/cc wrong: %v %s %s", len(seen), ps[0].CC, ps[4].CC)
	}
}

func staticKey() string {
	k := make([]byte, 256)
	for i := range k {
		k[i] = byte(i*7 + 3)
	}
	h := hex.EncodeToString(k)
	var b strings.Builder
	b.WriteString("-----BEGIN OpenVPN Static key V1-----\n")
	for i := 0; i < len(h); i += 32 {
		b.WriteString(h[i:i+32] + "\n")
	}
	b.WriteString("-----END OpenVPN Static key V1-----\n")
	return b.String()
}

func TestHardResetPackets(t *testing.T) {
	sid := [8]byte{1, 2, 3, 4, 5, 6, 7, 8}
	now := time.Unix(1700000000, 0)
	plain, _ := BuildHardReset(&Info{}, sid, now)
	if len(plain) != 14 || plain[0] != 0x38 {
		t.Fatalf("plain reset % x", plain)
	}
	// tls-auth, key-direction 1, SHA1
	in, err := ParseInfo("client\nremote h 1194\nkey-direction 1\n<tls-auth>\n" + staticKey() + "</tls-auth>\n")
	if err != nil || in.TLSAuth == nil {
		t.Fatalf("tls-auth key not parsed: %v", err)
	}
	ta, _ := BuildHardReset(in, sid, now)
	if len(ta) != 1+8+20+8+5 {
		t.Fatalf("tls-auth reset len %d", len(ta))
	}
	m := hmac.New(sha1.New, in.TLSAuth[192:212])
	m.Write(ta[29:37])
	m.Write(ta[0:9])
	m.Write(ta[37:])
	if !hmac.Equal(m.Sum(nil), ta[9:29]) {
		t.Fatal("tls-auth HMAC mismatch")
	}
	// tls-crypt: verify like a server would (decrypt with key[1] cipher, check tag)
	in2, _ := ParseInfo("client\nremote h 1194\n<tls-crypt>\n" + staticKey() + "</tls-crypt>\n")
	tc, _ := BuildHardReset(in2, sid, now)
	if len(tc) != 1+8+8+32+5 {
		t.Fatalf("tls-crypt reset len %d", len(tc))
	}
	header, tag, ct := tc[:17], tc[17:49], tc[49:]
	blk, _ := aes.NewCipher(in2.TLSCrypt[128:160])
	pt := make([]byte, len(ct))
	cipher.NewCTR(blk, tag[:16]).XORKeyStream(pt, ct)
	mm := hmac.New(sha256.New, in2.TLSCrypt[192:224])
	mm.Write(header)
	mm.Write(pt)
	if !hmac.Equal(mm.Sum(nil), tag) || binary.BigEndian.Uint32(header[9:13]) != 1 {
		t.Fatal("tls-crypt tag mismatch")
	}
}

// fake OpenVPN servers answering a hard reset with P_CONTROL_HARD_RESET_SERVER_V2
func TestProbeFakeServers(t *testing.T) {
	reply := append([]byte{opControlHardResetServerV2 << 3}, make([]byte, 21)...)
	// UDP
	uc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer uc.Close()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, a, err := uc.ReadFrom(buf)
			if err != nil {
				return
			}
			if n >= 14 && buf[0]>>3 == opControlHardResetClientV2 {
				uc.WriteTo(reply, a)
			}
		}
	}()
	// TCP
	tl, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tl.Close()
	go func() {
		for {
			c, err := tl.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				var lb [2]byte
				if _, err := io.ReadFull(c, lb[:]); err != nil {
					return
				}
				b := make([]byte, binary.BigEndian.Uint16(lb[:]))
				if _, err := io.ReadFull(c, b); err != nil || b[0]>>3 != opControlHardResetClientV2 {
					return
				}
				out := make([]byte, 2+len(reply))
				binary.BigEndian.PutUint16(out, uint16(len(reply)))
				copy(out[2:], reply)
				c.Write(out)
			}(c)
		}
	}()
	// a TCP port that accepts but never speaks OpenVPN
	sl, _ := net.Listen("tcp", "127.0.0.1:0")
	defer sl.Close()
	go func() {
		for {
			c, err := sl.Accept()
			if err != nil {
				return
			}
			go func() { time.Sleep(3 * time.Second); c.Close() }()
		}
	}()
	ctx := context.Background()
	up := uc.LocalAddr().(*net.UDPAddr).Port
	tp := tl.Addr().(*net.TCPAddr).Port
	sp := sl.Addr().(*net.TCPAddr).Port
	if r := Probe(ctx, Remote{"127.0.0.1", up, "udp"}, &Info{}, 2*time.Second); !r.OK {
		t.Fatalf("udp probe failed: %+v", r)
	}
	if r := Probe(ctx, Remote{"127.0.0.1", tp, "tcp"}, &Info{}, 2*time.Second); !r.OK || r.TCPMs < 0 {
		t.Fatalf("tcp probe failed: %+v", r)
	}
	if r := Probe(ctx, Remote{"127.0.0.1", sp, "tcp"}, &Info{}, 800*time.Millisecond); r.OK {
		t.Fatalf("silent server must fail: %+v", r)
	}
	if r := Probe(ctx, Remote{"127.0.0.1", 1, "tcp"}, &Info{}, 800*time.Millisecond); r.OK {
		t.Fatalf("closed port must fail: %+v", r)
	}
	// ProbeAll on profiles
	cfgU := "client\nproto udp\nremote 127.0.0.1 " + itoa(up) + "\n"
	cfgT := "client\nproto tcp\nremote 127.0.0.1 " + itoa(tp) + "\n"
	ps := []*Profile{{ID: "u", Host: "127.0.0.1", Port: up, Proto: "udp", Config: cfgU}, {ID: "t", Host: "127.0.0.1", Port: tp, Proto: "tcp", Config: cfgT}}
	res := ProbeAll(ctx, ps, 4, 2*time.Second, nil, nil)
	if res.OK != 2 || !ps[0].OK || !ps[1].OK || ps[0].RTT <= 0 {
		t.Fatalf("ProbeAll: %+v %+v %+v", res, ps[0].View(), ps[1].View())
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

func writeFile(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestInlineFiles(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir+"/ca.crt", "-----BEGIN CERTIFICATE-----\nAAA\n-----END CERTIFICATE-----\n")
	writeFile(t, dir+"/ta.key", staticKey())
	out := InlineFiles("client\nremote h 1194\nca ca.crt\ntls-auth ta.key 1\n", dir)
	in, err := ParseInfo(out)
	if err != nil || in.Inline["ca"] == "" || in.TLSAuth == nil || in.KeyDirection != 1 {
		t.Fatalf("inline failed: %v\n%s", err, out)
	}
}
