package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SingBox wraps the sidecar binary.
type SingBox struct {
	Bin     string // path to sing-box(.exe)
	WorkDir string // where temp configs are written
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// FreePort asks the OS for a free localhost TCP port.
func FreePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// FreePorts reserves n distinct ports (listening on all of them at once so they are distinct).
func FreePorts(n int) ([]int, error) {
	var ls []net.Listener
	defer func() {
		for _, l := range ls {
			l.Close()
		}
	}()
	var ps []int
	for i := 0; i < n; i++ {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		ls = append(ls, l)
		ps = append(ps, l.Addr().(*net.TCPAddr).Port)
	}
	return ps, nil
}

func (s *SingBox) writeConfig(cfg any, prefix string) (string, error) {
	if err := os.MkdirAll(s.WorkDir, 0o755); err != nil {
		return "", err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	p := filepath.Join(s.WorkDir, fmt.Sprintf("%s-%s.json", prefix, randHex(4)))
	return p, os.WriteFile(p, b, 0o600)
}

// Check runs `sing-box check -c` on a config. Returns nil or an error with sing-box's message.
func (s *SingBox) Check(ctx context.Context, cfg any) error {
	p, err := s.writeConfig(cfg, "check")
	if err != nil {
		return err
	}
	defer os.Remove(p)
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, s.Bin, "check", "-c", p, "--disable-color")
	cmd.Dir = s.WorkDir
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	return nil
}

// Version returns `sing-box version` first line.
func (s *SingBox) Version() string {
	cmd := exec.Command(s.Bin, "version")
	hideWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	return strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
}

// Proc is a running sing-box instance with a clash API.
type Proc struct {
	cmd      *exec.Cmd
	cfgPath  string
	APIPort  int
	Secret   string
	done     chan struct{}
	exitErr  error
	mu       sync.Mutex
	logTail  []string
	OnLog    func(line string)
	stopOnce sync.Once
}

type lineWriter struct {
	p   *Proc
	buf []byte
}

func (w *lineWriter) Write(b []byte) (int, error) {
	w.buf = append(w.buf, b...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimRight(string(w.buf[:i]), "\r")
		w.buf = w.buf[i+1:]
		w.p.mu.Lock()
		w.p.logTail = append(w.p.logTail, line)
		if len(w.p.logTail) > 60 {
			w.p.logTail = w.p.logTail[len(w.p.logTail)-60:]
		}
		cb := w.p.OnLog
		w.p.mu.Unlock()
		if cb != nil {
			cb(line)
		}
	}
	return len(b), nil
}

// Tail returns recent log lines.
func (p *Proc) Tail() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.Join(p.logTail, "\n")
}

// Start launches sing-box with the given config (clash api must already be set via WithClashAPI).
func (s *SingBox) Start(cfg map[string]any, apiPort int, secret string, onLog func(string)) (Instance, error) {
	p, err := s.writeConfig(cfg, "run")
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(s.Bin, "run", "-c", p, "-D", s.WorkDir, "--disable-color")
	cmd.Dir = s.WorkDir
	hideWindow(cmd)
	proc := &Proc{cmd: cmd, cfgPath: p, APIPort: apiPort, Secret: secret, done: make(chan struct{}), OnLog: onLog}
	lw := &lineWriter{p: proc}
	cmd.Stdout = lw
	cmd.Stderr = lw
	if err := cmd.Start(); err != nil {
		os.Remove(p)
		return nil, err
	}
	attachChild(cmd)
	trackPID(cmd.Process.Pid)
	go func() {
		proc.exitErr = cmd.Wait()
		untrackPID(cmd.Process.Pid)
		close(proc.done)
	}()
	return proc, nil
}

// Done is closed when the process exits.
func (p *Proc) Done() <-chan struct{} { return p.done }

// Stop kills the process and removes its config.
func (p *Proc) Stop() {
	p.stopOnce.Do(func() {
		if p.cmd.Process != nil {
			_ = p.cmd.Process.Kill()
		}
		select {
		case <-p.done:
		case <-time.After(3 * time.Second):
		}
		os.Remove(p.cfgPath)
	})
}

var apiClient = &http.Client{Transport: &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 256, MaxConnsPerHost: 0}}

func (p *Proc) api(ctx context.Context, method, path string) (*http.Response, error) {
	return clashAPICall(ctx, p.APIPort, p.Secret, method, path)
}

func clashAPICall(ctx context.Context, port int, secret, method, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, fmt.Sprintf("http://127.0.0.1:%d%s", port, path), nil)
	if err != nil {
		return nil, err
	}
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	return apiClient.Do(req)
}

// WaitReady polls the clash API until it answers or the process dies.
func (p *Proc) WaitReady(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-p.done:
			return fmt.Errorf("sing-box exited: %v\n%s", p.exitErr, p.Tail())
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		c, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		resp, err := p.api(c, "GET", "/version")
		cancel()
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("sing-box api not ready after %s\n%s", timeout, p.Tail())
}

// Delay calls GET /proxies/{tag}/delay. Returns ms or error.
func (p *Proc) Delay(ctx context.Context, tag, testURL string, timeoutMs int) (int, error) {
	path := fmt.Sprintf("/proxies/%s/delay?timeout=%d&url=%s", tag, timeoutMs, urlQueryEscape(testURL))
	c, cancel := context.WithTimeout(ctx, time.Duration(timeoutMs+3000)*time.Millisecond)
	defer cancel()
	resp, err := p.api(c, "GET", path)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return 0, fmt.Errorf("delay %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var r struct {
		Delay int `json:"delay"`
	}
	if err := json.Unmarshal(body, &r); err != nil || r.Delay <= 0 {
		return 0, fmt.Errorf("bad delay response: %s", body)
	}
	return r.Delay, nil
}

// Traffic streams /traffic (up/down bytes per second) until ctx done.
func (p *Proc) Traffic(ctx context.Context, fn func(up, down int64)) error {
	return ClashTraffic(ctx, p.APIPort, p.Secret, fn)
}

// ClashTraffic streams the clash API /traffic endpoint of any sing-box instance (sidecar or in-process).
func ClashTraffic(ctx context.Context, apiPort int, secret string, fn func(up, down int64)) error {
	resp, err := clashAPICall(ctx, apiPort, secret, "GET", "/traffic")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(resp.Body)
	for {
		var t struct {
			Up   int64 `json:"up"`
			Down int64 `json:"down"`
		}
		if err := dec.Decode(&t); err != nil {
			return err
		}
		fn(t.Up, t.Down)
	}
}

func urlQueryEscape(s string) string {
	r := strings.NewReplacer("%", "%25", "&", "%26", "?", "%3F", "=", "%3D", "#", "%23", " ", "%20", "+", "%2B")
	return r.Replace(s)
}

// ---------- config builders ----------

// ClashAPI block.
func clashAPI(port int, secret string) map[string]any {
	return map[string]any{"clash_api": map[string]any{
		"external_controller": fmt.Sprintf("127.0.0.1:%d", port),
		"secret":              secret,
	}}
}

// testDNS adds the DNS part of a test config. With in-app DNS on (the historical behaviour) a
// sing-box "local" DNS server resolves server domains; with it off there is no DNS block at all
// and sing-box falls back to the plain system resolver. Neither ever uses DoH or the tunnel.
func testDNS(cfg map[string]any, route map[string]any, inAppDNS bool) {
	if !inAppDNS {
		return
	}
	cfg["dns"] = map[string]any{
		"servers":  []any{map[string]any{"type": "local", "tag": "local"}},
		"strategy": "prefer_ipv4",
	}
	route["default_domain_resolver"] = "local"
}

// TestConfig: many outbounds, no inbounds, only clash api (used for `sing-box check` validation).
func TestConfig(outbounds []map[string]any, apiPort int, secret string, inAppDNS bool) map[string]any {
	obs := append([]map[string]any{}, outbounds...)
	obs = append(obs, map[string]any{"type": "direct", "tag": "direct"})
	route := map[string]any{"final": "direct"}
	cfg := map[string]any{
		"log":          map[string]any{"level": "error"},
		"outbounds":    obs,
		"route":        route,
		"experimental": clashAPI(apiPort, secret),
	}
	testDNS(cfg, route, inAppDNS)
	return cfg
}

// MultiInboundConfig: one mixed inbound per outbound, inbound i routed to outbound i.
func MultiInboundConfig(outbounds []map[string]any, ports []int, apiPort int, secret string, inAppDNS bool) map[string]any {
	var inbounds []any
	var rules []any
	for i, ob := range outbounds {
		tag := ob["tag"].(string)
		inTag := "in-" + tag
		inbounds = append(inbounds, map[string]any{"type": "mixed", "tag": inTag, "listen": "127.0.0.1", "listen_port": ports[i]})
		rules = append(rules, map[string]any{"inbound": []string{inTag}, "action": "route", "outbound": tag})
	}
	obs := append([]map[string]any{}, outbounds...)
	obs = append(obs, map[string]any{"type": "direct", "tag": "direct"})
	route := map[string]any{"rules": rules, "final": "direct"}
	cfg := map[string]any{
		"log":          map[string]any{"level": "error"},
		"inbounds":     inbounds,
		"outbounds":    obs,
		"route":        route,
		"experimental": clashAPI(apiPort, secret),
	}
	testDNS(cfg, route, inAppDNS)
	return cfg
}

// ConnectOptions control the live connection config.
type ConnectOptions struct {
	Mode      string // "tun" or "proxy"
	Port      int    // mixed inbound port (default 10809)
	AllowLAN  bool   // listen on 0.0.0.0 instead of 127.0.0.1
	TunnelDNS bool   // in-app DNS: DoH through the tunnel (+ hijack-dns in TUN). Off = system resolver
	RemoteDNS string // e.g. 1.1.1.1 (DoH over the tunnel)
	ServerIPs []string
	APIPort   int
	Secret    string
	SelfExe   []string // process names that must bypass the tunnel (our app + test sidecars)
	LogLevel  string
	// Android: the TUN comes from the app's VpnService (platform interface). The app itself is
	// excluded from the VPN by the VpnService, so there are no process rules and no interface binding.
	Android bool

	// Backups: extra servers for auto-failover. With backups the "proxy" tag becomes a selector over
	// p0 (the chosen server) and p1..pN; the failover watchdog switches it through the clash API.
	Backups []map[string]any
	// Warp: chain a WARP WireGuard tunnel through the proxy (exit = Cloudflare). nil = off.
	Warp         *WarpAccount
	WarpEndpoint string
	// IranDirect: Iranian domains/IPs go direct. RuleDir holds geoip-ir.srs / geosite-ir.srs.
	IranDirect    bool
	RuleDir       string
	DirectDomains []string
}

// ConnectConfig builds the full config for a live connection through one outbound.
func ConnectConfig(proxy map[string]any, o ConnectOptions) map[string]any {
	if o.Port == 0 {
		o.Port = 10809
	}
	if o.RemoteDNS == "" {
		o.RemoteDNS = "1.1.1.1"
	}
	if o.LogLevel == "" {
		o.LogLevel = "info"
	}
	// in-app DNS is needed whenever sing-box must answer DNS itself: tunnel DNS on, or TUN mode
	// (Windows points the adapter's DNS at the tun, so queries arrive there and must be answered)
	needDNS := o.TunnelDNS || o.Mode == "tun"
	member := func(src map[string]any, tag string) map[string]any {
		ob := map[string]any{}
		for k, v := range src {
			ob[k] = v
		}
		ob["tag"] = tag
		applyFragment(ob)
		if needDNS {
			// the server's own domain is resolved with the local (system) DNS, never through the tunnel
			ob["domain_resolver"] = map[string]any{"server": "local", "strategy": "prefer_ipv4"}
		}
		return ob
	}
	var outbounds []any
	if len(o.Backups) > 0 {
		tags := []string{"p0"}
		outbounds = append(outbounds, member(proxy, "p0"))
		for i, b := range o.Backups {
			tag := fmt.Sprintf("p%d", i+1)
			tags = append(tags, tag)
			outbounds = append(outbounds, member(b, tag))
		}
		outbounds = append([]any{map[string]any{
			"type": "selector", "tag": "proxy", "outbounds": tags, "default": "p0",
			"interrupt_exist_connections": true,
		}}, outbounds...)
	} else {
		outbounds = append(outbounds, member(proxy, "proxy"))
	}
	outbounds = append(outbounds, map[string]any{"type": "direct", "tag": "direct"})
	// exit: where user traffic finally leaves. "warp" = WARP tunnel carried through the proxy.
	// With WARP the exit is a selector [warp, proxy] so WARP can be dropped live (no restart) when
	// the server cannot carry it.
	exit := "proxy"
	if o.Warp.Valid() {
		exit = "exit"
		outbounds = append(outbounds, map[string]any{
			"type": "selector", "tag": "exit", "outbounds": []string{"warp", "proxy"}, "default": "warp",
			"interrupt_exist_connections": true,
		})
	}

	listen := "127.0.0.1"
	if o.AllowLAN {
		listen = "0.0.0.0"
	}
	inbounds := []any{}
	if o.Mode == "tun" && o.Android {
		inbounds = append(inbounds, map[string]any{
			"type":       "tun",
			"tag":        "tun-in",
			"address":    []string{"172.19.0.1/30", "fdfe:dcba:9876::1/126"},
			"mtu":        9000,
			"auto_route": true,
			"stack":      "gvisor",
		})
	} else if o.Mode == "tun" {
		inbounds = append(inbounds, map[string]any{
			"type":           "tun",
			"tag":            "tun-in",
			"interface_name": "VeePeeEn",
			"address":        []string{"172.19.0.1/30", "fdfe:dcba:9876::1/126"},
			"mtu":            9000,
			"auto_route":     true,
			"strict_route":   true,
			"stack":          "mixed",
		})
	}
	inbounds = append(inbounds, map[string]any{"type": "mixed", "tag": "mixed-in", "listen": listen, "listen_port": o.Port})

	rules := []any{map[string]any{"action": "sniff"}}
	if needDNS {
		rules = append(rules, map[string]any{"protocol": "dns", "action": "hijack-dns"})
	}
	rules = append(rules, map[string]any{"ip_is_private": true, "action": "route", "outbound": "direct"})
	if len(o.ServerIPs) > 0 {
		var cidrs []string
		for _, ip := range o.ServerIPs {
			if strings.Contains(ip, ":") {
				cidrs = append(cidrs, ip+"/128")
			} else {
				cidrs = append(cidrs, ip+"/32")
			}
		}
		// belt and braces: traffic to the proxy server itself never re-enters the tunnel
		rules = append(rules, map[string]any{"ip_cidr": cidrs, "action": "route", "outbound": "direct"})
	}
	var ruleSets []any
	if o.IranDirect && o.RuleDir != "" {
		ruleSets = []any{
			map[string]any{"type": "local", "tag": "geosite-ir", "format": "binary", "path": filepath.Join(o.RuleDir, "geosite-ir.srs")},
			map[string]any{"type": "local", "tag": "geoip-ir", "format": "binary", "path": filepath.Join(o.RuleDir, "geoip-ir.srs")},
		}
		rules = append(rules,
			map[string]any{"domain_suffix": []string{"ir"}, "action": "route", "outbound": "direct"},
			map[string]any{"rule_set": []string{"geosite-ir", "geoip-ir"}, "action": "route", "outbound": "direct"},
		)
	}
	if len(o.DirectDomains) > 0 {
		rules = append(rules, map[string]any{"domain_suffix": o.DirectDomains, "action": "route", "outbound": "direct"})
	}
	// explicit use of the local SOCKS/HTTP port always goes through the VPN
	rules = append(rules, map[string]any{"inbound": []string{"mixed-in"}, "action": "route", "outbound": exit})
	if o.Mode == "tun" && len(o.SelfExe) > 0 && !o.Android {
		// our own tester traffic (and its sing-box test sidecars) must test the real direct path
		rules = append(rules, map[string]any{"process_name": o.SelfExe, "action": "route", "outbound": "direct"})
	}

	route := map[string]any{
		"rules":                 rules,
		"final":                 exit,
		"auto_detect_interface": !o.Android,
	}
	if len(ruleSets) > 0 {
		route["rule_set"] = ruleSets
	}
	cfg := map[string]any{
		"log":          map[string]any{"level": o.LogLevel, "timestamp": true},
		"inbounds":     inbounds,
		"outbounds":    outbounds,
		"route":        route,
		"experimental": clashAPI(o.APIPort, o.Secret),
	}
	if exit == "exit" {
		cfg["endpoints"] = []any{warpEndpoint(o.Warp, o.WarpEndpoint, "proxy")}
	}
	// Iranian / user-listed direct domains are resolved by the system resolver, not DoH via the VPN
	var dnsRules []any
	if o.IranDirect && len(ruleSets) > 0 {
		dnsRules = append(dnsRules,
			map[string]any{"domain_suffix": []string{"ir"}, "action": "route", "server": "local"},
			map[string]any{"rule_set": []string{"geosite-ir"}, "action": "route", "server": "local"})
	}
	if len(o.DirectDomains) > 0 {
		dnsRules = append(dnsRules, map[string]any{"domain_suffix": o.DirectDomains, "action": "route", "server": "local"})
	}
	switch {
	case o.TunnelDNS:
		// apps' DNS -> DoH (o.RemoteDNS) carried through the proxy
		route["default_domain_resolver"] = map[string]any{"server": "local", "strategy": "prefer_ipv4"}
		cfg["dns"] = map[string]any{
			"servers": []any{
				map[string]any{"type": "https", "tag": "remote", "server": o.RemoteDNS, "detour": "proxy"},
				map[string]any{"type": "local", "tag": "local"},
			},
			"final":    "remote",
			"strategy": "ipv4_only",
		}
		if len(dnsRules) > 0 {
			cfg["dns"].(map[string]any)["rules"] = dnsRules
		}
	case o.Mode == "tun":
		// tunnel DNS off in TUN: queries that land on the adapter are relayed to the system's own
		// resolver over the physical interface (direct, never via the proxy, no DoH)
		route["default_domain_resolver"] = map[string]any{"server": "local", "strategy": "prefer_ipv4"}
		cfg["dns"] = map[string]any{
			"servers":  []any{map[string]any{"type": "local", "tag": "local"}},
			"final":    "local",
			"strategy": "ipv4_only",
		}
	default:
		// tunnel DNS off in proxy mode: no DNS block at all; apps resolve with the system resolver
		// themselves (or hand the hostname to the proxy), sing-box uses the plain system resolver
	}
	return cfg
}

var outboundIdxRe = regexp.MustCompile(`outbounds?\[(\d+)\]`)

// BadOutboundIndex extracts the outbound index sing-box complains about, or -1.
func BadOutboundIndex(msg string) int {
	m := outboundIdxRe.FindStringSubmatch(msg)
	if m == nil {
		return -1
	}
	i, _ := strconv.Atoi(m[1])
	return i
}

var tagRe = regexp.MustCompile(`\[(n\d+)\]`)

// BadOutboundTag extracts an "n123"-style tag from a runtime error, or "".
func BadOutboundTag(msg string) string {
	m := tagRe.FindStringSubmatch(msg)
	if m == nil {
		return ""
	}
	return m[1]
}
