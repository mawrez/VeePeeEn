package vpncore

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"

	"veepeeen/core"
)

func testEngine(t *testing.T) *inprocEngine {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "tmp"), 0o755)
	return &inprocEngine{dataDir: dir, tmpDir: filepath.Join(dir, "tmp"), platform: func() adapter.PlatformInterface { return &platform{} }}
}

const sampleVless = "vless://bf000d23-0752-40b4-affe-68f7707a9661@1.2.3.4:443?encryption=none&flow=xtls-rprx-vision&security=reality&sni=www.apple.com&fp=chrome&pbk=SbVKOEMjK0sIlbwg4akyBg5mL5KZwwB-e-7S3ApaX0U&sid=6ba85179e30d4fc2&type=tcp#%F0%9F%87%A9%F0%9F%87%AA%20Reality"

func TestInprocCheckAndStart(t *testing.T) {
	e := testEngine(t)
	n, err := core.ParseLink(sampleVless)
	if err != nil {
		t.Fatal(err)
	}
	if n.Name != "Reality" {
		t.Errorf("flag not stripped: %q", n.Name)
	}
	ob := core.CloneOutbound(n, "n0")
	if err := e.Check(context.Background(), core.TestConfig([]map[string]any{ob}, 9, "x", true)); err != nil {
		t.Fatalf("check: %v", err)
	}
	// a broken outbound must be reported with its index
	bad := map[string]any{"type": "shadowsocks", "tag": "n1", "server": "1.2.3.4", "server_port": 443, "method": "no-such-cipher", "password": "x"}
	err = e.Check(context.Background(), core.TestConfig([]map[string]any{ob, bad}, 9, "x", true))
	t.Logf("bad check: %v (index %d)", err, core.BadOutboundIndex(errString(err)))
	if err == nil || core.BadOutboundIndex(err.Error()) != 1 {
		t.Errorf("expected an error naming outbounds[1]")
	}
	ports, _ := core.FreePorts(2)
	inst, err := e.Start(core.MultiInboundConfig([]map[string]any{ob}, ports[:1], ports[1], "s", true), ports[1], "s", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := inst.WaitReady(context.Background(), time.Second); err != nil {
		t.Fatalf("start: %v", err)
	}
	inst.Stop()
	select {
	case <-inst.Done():
	default:
		t.Error("Done not closed after Stop")
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestConnectConfigAndroid(t *testing.T) {
	e := testEngine(t)
	n, _ := core.ParseLink(sampleVless)
	for _, dnsOn := range []bool{true, false} {
		cfg := core.ConnectConfig(n.Outbound, core.ConnectOptions{Mode: "tun", Port: 10809, TunnelDNS: dnsOn, APIPort: 9090, Secret: "x", Android: true, ServerIPs: []string{"1.2.3.4"}})
		if err := e.Check(context.Background(), cfg); err != nil {
			t.Errorf("android connect config (tunnelDNS=%v) rejected: %v", dnsOn, err)
		}
	}
}

// TestLiveTester runs the real pipeline on live subscriptions (VEEPEEEN_LIVE=N limits nodes).
func TestLiveTester(t *testing.T) {
	lim, _ := strconv.Atoi(os.Getenv("VEEPEEEN_LIVE"))
	if lim == 0 {
		t.Skip("set VEEPEEEN_LIVE=N to run")
	}
	e := testEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	subs := core.DefaultSubscriptions()[:1]
	res := core.FetchAll(ctx, subs, "", nil)
	if res[0].Err != nil {
		t.Fatalf("fetch: %v", res[0].Err)
	}
	nodes, st, _ := core.ParseSources([]core.SourceLinks{{Name: subs[0].Name, Links: res[0].Links}})
	t.Logf("parsed %d of %d", st.Parsed, st.Lines)
	if len(nodes) > lim {
		nodes = nodes[:lim]
	}
	s := core.DefaultSettings()
	s.MaxDeep = 5
	s.TLSFragment = os.Getenv("VEEPEEEN_FRAG") != ""
	s.BatchSize = 100
	tr := &core.Tester{SB: e, S: s, Log: func(l string) { t.Log(l) }}
	results, sc := tr.Run(ctx, nodes)
	t.Logf("counts: %+v", sc)
	for i, r := range results {
		if i >= 8 {
			break
		}
		t.Logf("%-30.30s %-6s warm %4d cold %4d exit %s %s clean %d %s", r.Name, r.Proto, r.Delay, r.ColdMs, r.ExitIP, r.CC, r.Clean, r.CleanLabel)
	}
	if len(results) == 0 {
		return
	}
	// live connection through the shared Connector (proxy mode: no TUN off-device)
	port, _ := core.FreePort()
	states := make(chan core.ConnState, 64)
	c := &core.Connector{SB: e, Store: &core.Store{Dir: t.TempDir()}, Android: true,
		OnState: func(s core.ConnState) {
			select {
			case states <- s:
			default:
			}
		}}
	cs := core.DefaultSettings()
	cs.Mode, cs.Port = "proxy", port
	cs.TLSFragment = s.TLSFragment
	if err := c.Connect(results[0], cs); err != nil {
		t.Fatalf("connect: %v", err)
	}
	time.Sleep(4 * time.Second)
	cst := c.State()
	t.Logf("conn state: %s via %s, warm %d cold %d, total down %d", cst.State, cst.ServerName, cst.Latency, cst.ColdLatency, cst.TotalDown)
	if cst.State != "connected" {
		t.Errorf("not connected: %+v", cst)
	}
	c.Disconnect()
	if c.State().State != "disconnected" {
		t.Errorf("not disconnected")
	}
	// 1.4.0: WARP chain + failover + Iran direct through the same server
	acc, err := core.RegisterWarp(ctx, "")
	if err != nil {
		t.Logf("warp register: %v", err)
		return
	}
	dir, _ := core.EnsureRuleSets(filepath.Join(t.TempDir(), "rules"))
	c.RuleDir = dir
	c.Warp = func() *core.WarpAccount { return acc }
	c.Candidates = func() []*core.Result { return results }
	c.OnLog = func(l string) { t.Log(l) }
	cs.WarpChain, cs.WarpFallback, cs.Failover, cs.FailoverPool, cs.IranDirect = true, true, true, 3, true
	for i, r := range results {
		if i >= 6 {
			break
		}
		cs.Failover = i%2 == 1
		if err := c.Connect(r, cs); err != nil {
			t.Errorf("feature connect: %v", err)
			continue
		}
		time.Sleep(14 * time.Second)
		st := c.State()
		t.Logf("failover=%v feature conn via %s (%s): state %s warp=%v exit=%s %s backups=%d latency=%d note=%q", cs.Failover, r.Name, r.Proto, st.State, st.Warp, st.ExitIP, st.ExitCC, st.Backups, st.Latency, st.Note)
		_ = i
		c.Disconnect()
	}
}

// TestConnectConfigFeatures: WARP chain + failover selector + Iran rule sets must be accepted and start.
func TestConnectConfigFeatures(t *testing.T) {
	e := testEngine(t)
	n, _ := core.ParseLink(sampleVless)
	b := map[string]any{"type": "trojan", "server": "5.6.7.8", "server_port": 443, "password": "x", "tls": map[string]any{"enabled": true, "server_name": "example.com"}}
	dir, err := core.EnsureRuleSets(filepath.Join(t.TempDir(), "rules"))
	if err != nil {
		t.Fatal(err)
	}
	acc := &core.WarpAccount{PrivateKey: "SHVqHEGI7k2+OQ/oWMmWY2EQObbRQjRBdDPimh0h1WY=", PeerPublic: "bmXOC+F1FxEMF9dyiK2H5/1SUtzH0JuVo51h2wPfgyo=", AddrV4: "172.16.0.2", AddrV6: "2606:4700:110:8a36:df92:102a:9602:fa18", Reserved: []int{1, 2, 3}}
	for _, mode := range []string{"tun", "proxy"} {
		for _, dnsOn := range []bool{true, false} {
			cfg := core.ConnectConfig(n.Outbound, core.ConnectOptions{Mode: mode, Port: 10809, TunnelDNS: dnsOn, APIPort: 9090, Secret: "x", Android: true,
				ServerIPs: []string{"1.2.3.4"}, Backups: []map[string]any{b}, Warp: acc, IranDirect: true, RuleDir: dir, DirectDomains: []string{"example.org"}})
			if err := e.Check(context.Background(), cfg); err != nil {
				t.Errorf("feature config (mode=%s tunnelDNS=%v) rejected: %v", mode, dnsOn, err)
			}
		}
	}
	ports, _ := core.FreePorts(2)
	cfg := core.ConnectConfig(n.Outbound, core.ConnectOptions{Mode: "proxy", Port: ports[0], TunnelDNS: true, APIPort: ports[1], Secret: "s",
		Backups: []map[string]any{b}, Warp: acc, IranDirect: true, RuleDir: dir})
	inst, err := e.Start(cfg, ports[1], "s", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Stop()
	if err := inst.WaitReady(context.Background(), 3*time.Second); err != nil {
		t.Fatalf("start: %v", err)
	}
	for _, sel := range [][2]string{{"proxy", "p1"}, {"exit", "proxy"}} {
		req, _ := http.NewRequest("PUT", "http://127.0.0.1:"+strconv.Itoa(ports[1])+"/proxies/"+sel[0], strings.NewReader(`{"name":"`+sel[1]+`"}`))
		req.Header.Set("Authorization", "Bearer s")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			t.Errorf("select %s=%s: %d", sel[0], sel[1], resp.StatusCode)
		}
	}
}
