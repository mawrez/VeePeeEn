package vpncore

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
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
}
