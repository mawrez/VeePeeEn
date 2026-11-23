package core

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// ConnState is pushed to the UI.
type ConnState struct {
	State       string `json:"state"` // disconnected|connecting|connected|error
	Error       string `json:"error,omitempty"`
	ServerID    string `json:"serverId"`
	ServerName  string `json:"serverName"`
	Proto       string `json:"proto"`
	CC          string `json:"cc"`
	Mode        string `json:"mode"`
	Port        int    `json:"port"`
	SystemProxy bool   `json:"systemProxy"`
	Since       int64  `json:"since"`
	Latency     int    `json:"latency"` // warm (keep-alive) request through the live connection
	ColdLatency int    `json:"coldLatency"`
	TunnelDNS   bool   `json:"tunnelDns"`
	Up          int64  `json:"up"`   // bytes/s
	Down        int64  `json:"down"` // bytes/s
	TotalUp     int64  `json:"totalUp"`
	TotalDown   int64  `json:"totalDown"`
	// 1.4.0 connectivity
	Warp       bool   `json:"warp"`             // traffic leaves through Cloudflare WARP
	ExitIP     string `json:"exitIp,omitempty"` // what websites see
	ExitCC     string `json:"exitCc,omitempty"`
	Backups    int    `json:"backups"`  // failover servers kept ready
	Switches   int    `json:"switches"` // failovers done in this session
	IranDirect bool   `json:"iranDirect"`
	CleanIP    string `json:"cleanIp,omitempty"` // Cloudflare edge IP used (clean-IP feature)
	Note       string `json:"note,omitempty"`
	WarpAvail  bool   `json:"warpAvail,omitempty"` // WARP was dropped live and can be retried    // e.g. why WARP was dropped
}

// RuntimeState is persisted for crash recovery.
type RuntimeState struct {
	SysProxySet bool        `json:"sysProxySet"`
	Backup      ProxyBackup `json:"backup"`
}

// Connector manages the single live sing-box connection.
type Connector struct {
	SB        Engine
	Store     *Store
	OnState   func(ConnState)
	OnLog     func(string)
	SelfNames []string
	Android   bool // build the TUN config for an Android VpnService (platform TUN, no process rules)
	// RuleDir holds the bundled Iran rule sets (EnsureRuleSets). Warp returns the saved WARP account.
	// Candidates returns the latest tested servers, best first (failover backups come from it).
	RuleDir    string
	Warp       func() *WarpAccount
	Candidates func() []*Result

	mu     sync.Mutex
	proc   Instance
	cancel context.CancelFunc
	st     ConnState
	gen    int
	live   *liveConn
}

// liveConn is what the WARP retry / drop needs from the current connection.
type liveConn struct {
	ctx      context.Context
	apiPort  int
	secret   string
	port     int
	testURL  string
	warp     bool // the config has a WARP exit
	name     string
	dropping atomic.Bool
}

// warpAnswers reports whether any request gets through the WARP exit: up to 3 tries of 12 s, or
// download traffic flowing (lastDown) after a failed try (user traffic is getting through).
func warpAnswers(ctx context.Context, cl *http.Client, testURL string, lastDown *atomic.Int64) bool {
	start := time.Now().Unix()
	for i := 0; i < 3 && ctx.Err() == nil; i++ {
		if _, _, err := timedGet(ctx, cl, testURL, 12*time.Second); err == nil {
			return true
		}
		if lastDown != nil && lastDown.Load() > start {
			return true
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
	return false
}

// refreshLatency measures latency and exit IP through the connection. Failures only log.
func (c *Connector) refreshLatency(ctx context.Context, cl *http.Client, s Settings) {
	timeout := time.Duration(s.DelayTimeoutMs)*time.Millisecond + 4*time.Second
	pr, err := ProbeLatency(ctx, cl, s.TestURL, 2, timeout)
	if err != nil {
		if ctx.Err() == nil {
			c.logf("latency check through the connection failed (connection left as is): %v", err)
		}
	} else {
		c.push(func(st *ConnState) { st.Latency, st.ColdLatency = pr.Best, pr.Cold })
		c.logf("latency through the connection: %d ms warm, %d ms cold", pr.Best, pr.Cold)
	}
	if ip, cc, err := cfTrace(ctx, cl); err == nil {
		c.mu.Lock()
		warp := c.st.Warp
		c.mu.Unlock()
		c.push(func(st *ConnState) { st.ExitIP, st.ExitCC = ip, cc })
		c.logf("exit IP: %s (%s)%s", ip, cc, map[bool]string{true: " via Cloudflare WARP", false: ""}[warp])
	}
}

// dropWarp switches the exit to the plain server (live, no restart).
func (c *Connector) dropWarp(ctx context.Context, why string) {
	c.mu.Lock()
	lc := c.live
	c.mu.Unlock()
	if lc == nil || !lc.warp || !lc.dropping.CompareAndSwap(false, true) {
		return
	}
	defer lc.dropping.Store(false)
	if err := clashSelect(ctx, lc.apiPort, lc.secret, "exit", "proxy"); err != nil {
		c.logf("WARP fallback failed: %v", err)
		return
	}
	c.logf("%s; now using the server without WARP. Press Retry WARP to try again.", why)
	c.push(func(st *ConnState) {
		st.Warp, st.WarpAvail = false, true
		st.Note = "WARP didn't answer through this server, so you're connected without it."
	})
}

// RetryWarp switches the exit back to WARP and checks it. On failure it stays on the plain
// server (when the WARP fallback is on) and returns an error.
func (c *Connector) RetryWarp(fallback bool) error {
	c.mu.Lock()
	lc := c.live
	c.mu.Unlock()
	if lc == nil || !lc.warp || lc.ctx.Err() != nil {
		return fmt.Errorf("not connected with WARP (turn on WARP chaining and reconnect)")
	}
	ctx := lc.ctx
	if err := clashSelect(ctx, lc.apiPort, lc.secret, "exit", "warp"); err != nil {
		return err
	}
	c.push(func(st *ConnState) { st.Warp, st.WarpAvail, st.Note = true, false, "Checking WARP…" })
	cl := proxyClient(nil, lc.port, 0, 20*time.Second)
	defer closeClient(cl)
	if warpAnswers(ctx, cl, lc.testURL, nil) {
		c.logf("WARP is answering again through %s", lc.name)
		c.push(func(st *ConnState) { st.Note = "" })
		if ip, cc, err := cfTrace(ctx, cl); err == nil {
			c.push(func(st *ConnState) { st.ExitIP, st.ExitCC = ip, cc })
		}
		return nil
	}
	if fallback {
		c.dropWarp(ctx, "WARP still not answering through "+lc.name)
	}
	return fmt.Errorf("WARP didn't answer through this server")
}

const runtimeFile = "runtime.json"

// RecoverAfterCrash restores the system proxy if a previous run left it set.
func (c *Connector) RecoverAfterCrash() string {
	var rs RuntimeState
	if c.Store.Load(runtimeFile, &rs) && rs.SysProxySet {
		_ = RestoreSystemProxy(rs.Backup)
		_ = c.Store.Save(runtimeFile, RuntimeState{})
		return "restored system proxy left over from a previous session"
	}
	return ""
}

// State returns the current state.
func (c *Connector) State() ConnState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.st
}

func (c *Connector) push(update func(*ConnState)) {
	c.mu.Lock()
	update(&c.st)
	st := c.st
	c.mu.Unlock()
	if c.OnState != nil {
		c.OnState(st)
	}
}

func (c *Connector) logf(f string, a ...any) {
	if c.OnLog != nil {
		c.OnLog(fmt.Sprintf(f, a...))
	}
}

func resolveServer(host string) []string {
	if ip := net.ParseIP(host); ip != nil {
		return []string{ip.String()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range addrs {
		out = append(out, a.IP.String())
	}
	return out
}

// BuildConfig returns the config Connect would use (also used by the headless check).
func (c *Connector) BuildConfig(r *Result, s Settings, apiPort int, secret string) map[string]any {
	cfg, _ := c.buildConfig(r, s, apiPort, secret)
	return cfg
}

func (c *Connector) buildConfig(r *Result, s Settings, apiPort int, secret string) (map[string]any, []*Result) {
	o := ConnectOptions{
		Mode: s.Mode, Port: s.Port, AllowLAN: s.AllowLAN, TunnelDNS: s.TunnelDNS, RemoteDNS: s.RemoteDNS,
		ServerIPs: resolveServer(r.Server), APIPort: apiPort, Secret: secret, SelfExe: c.SelfNames, Android: c.Android,
		DirectDomains: ParseDomainList(s.DirectDomains),
	}
	if s.IranDirect && c.RuleDir != "" {
		o.IranDirect, o.RuleDir = true, c.RuleDir
	}
	if s.WarpChain && c.Warp != nil {
		if acc := c.Warp(); acc.Valid() {
			o.Warp, o.WarpEndpoint = acc, s.WarpEndpoint
		}
	}
	var backups []*Result
	if s.Failover && c.Candidates != nil {
		seen := map[string]bool{r.ID: true}
		for _, b := range c.Candidates() {
			if len(backups) >= s.FailoverPool {
				break
			}
			if b == nil || seen[b.ID] || b.Delay <= 0 || b.Outbound == nil {
				continue
			}
			seen[b.ID] = true
			backups = append(backups, b)
			o.Backups = append(o.Backups, b.Outbound)
			o.ServerIPs = append(o.ServerIPs, resolveServer(b.Server)...)
		}
	}
	return ConnectConfig(r.Outbound, o), backups
}

// Connect starts a connection through r.
func (c *Connector) Connect(r *Result, s Settings) error {
	s.Normalize()
	SetTLSFragment(s.TLSFragment)
	c.Disconnect()
	if s.Mode == "tun" && !IsElevated() {
		err := fmt.Errorf("TUN mode needs administrator rights: restart VeePeeEn as administrator or switch to Proxy mode")
		c.push(func(st *ConnState) { *st = ConnState{State: "error", Error: err.Error(), Mode: s.Mode} })
		return err
	}
	c.mu.Lock()
	c.gen++
	gen := c.gen
	c.mu.Unlock()
	note := ""
	cleanIP := ""
	if r.OrigServer != "" {
		cleanIP = r.Server
	}
	c.push(func(st *ConnState) {
		*st = ConnState{State: "connecting", ServerID: r.ID, ServerName: r.Name, Proto: r.Proto, CC: r.CC, Mode: s.Mode, Port: s.Port,
			TunnelDNS: s.TunnelDNS, IranDirect: s.IranDirect, CleanIP: cleanIP, Note: note}
	})
	fail := func(err error) error {
		c.push(func(st *ConnState) { st.State = "error"; st.Error = err.Error() })
		c.logf("connect failed: %v", err)
		return err
	}
	apiPort, err := FreePort()
	if err != nil {
		return fail(err)
	}
	secret := randHex(12)
	cfg, backups := c.buildConfig(r, s, apiPort, secret)
	warpOn := cfg["endpoints"] != nil
	ctx, cancel := context.WithCancel(context.Background())
	if err := c.SB.Check(ctx, cfg); err != nil && len(backups) > 0 {
		// a backup sing-box refuses must not block the chosen server: retry without failover
		c.logf("failover pool rejected (%s); connecting without backups", firstLine(err.Error()))
		s2 := s
		s2.Failover = false
		cfg, backups = c.buildConfig(r, s2, apiPort, secret)
		err = c.SB.Check(ctx, cfg)
		if err != nil {
			cancel()
			return fail(fmt.Errorf("config rejected by sing-box: %s", firstLine(err.Error())))
		}
	} else if err != nil {
		cancel()
		return fail(fmt.Errorf("config rejected by sing-box: %s", firstLine(err.Error())))
	}
	p, err := c.SB.Start(cfg, apiPort, secret, func(line string) { c.logf("[sing-box] %s", line) })
	if err != nil {
		cancel()
		return fail(err)
	}
	if err := p.WaitReady(ctx, 25*time.Second); err != nil {
		p.Stop()
		cancel()
		return fail(fmt.Errorf("sing-box did not start: %s", firstLine(err.Error())))
	}
	c.mu.Lock()
	c.proc, c.cancel = p, cancel
	c.mu.Unlock()

	sysSet := false
	if s.SystemProxy {
		backup, _ := ReadSystemProxy()
		// never back up our own setting as "the user's"
		if backup.Enable == 1 && backup.Server == fmt.Sprintf("127.0.0.1:%d", s.Port) {
			backup = ProxyBackup{Saved: true}
		}
		if err := SetSystemProxy(s.Port); err != nil {
			c.logf("system proxy: %v", err)
		} else {
			sysSet = true
			_ = c.Store.Save(runtimeFile, RuntimeState{SysProxySet: true, Backup: backup})
		}
	}
	c.push(func(st *ConnState) {
		st.State, st.Since, st.SystemProxy, st.Error = "connected", time.Now().Unix(), sysSet, ""
		st.Warp, st.Backups = warpOn, len(backups)
	})
	dnsDesc := "tunnel DNS (DoH " + s.RemoteDNS + " via proxy)"
	if !s.TunnelDNS {
		dnsDesc = "system DNS (tunnel DNS off)"
	}
	extras := ""
	if warpOn {
		extras += ", WARP chain"
	}
	if len(backups) > 0 {
		extras += fmt.Sprintf(", %d failover backups", len(backups))
	}
	if s.IranDirect && c.RuleDir != "" {
		extras += ", Iran direct"
	}
	if cleanIP != "" {
		extras += ", clean IP " + cleanIP
	}
	c.logf("connected via %s (%s, %s mode, mixed proxy 127.0.0.1:%d, %s%s)", r.Name, r.Proto, s.Mode, s.Port, dnsDesc, extras)

	var lastDown atomic.Int64 // unix time of the last second with download traffic (failover skips checks then)
	c.mu.Lock()
	c.live = &liveConn{ctx: ctx, apiPort: apiPort, secret: secret, port: s.Port, testURL: s.TestURL, warp: warpOn, name: r.Name}
	c.mu.Unlock()
	// WARP check, then latency + exit IP through the live connection (cold + warm, same method as the tester).
	// A slow or failed latency probe never drops WARP: only a WARP path that answers no request at all
	// (several tries, generous timeouts) while no data is flowing triggers the fallback.
	go func() {
		cl := proxyClient(nil, s.Port, 0, 20*time.Second)
		defer closeClient(cl)
		if warpOn {
			if !warpAnswers(ctx, cl, s.TestURL, &lastDown) && ctx.Err() == nil {
				if s.WarpFallback {
					c.dropWarp(ctx, "WARP never answered through "+r.Name)
				} else {
					c.logf("WARP isn't answering through %s; staying on WARP (fallback is off in Settings)", r.Name)
					c.push(func(st *ConnState) {
						st.Note = "WARP isn't answering through this server. Try another server, or turn on the WARP fallback."
					})
				}
			}
		}
		if ctx.Err() != nil {
			return
		}
		c.refreshLatency(ctx, cl, s)
	}()
	if len(backups) > 0 {
		go c.watchdog(ctx, gen, apiPort, secret, r, backups, s, &lastDown)
	}
	// traffic stream (reconnects if the stream drops)
	go func() {
		for ctx.Err() == nil {
			_ = p.Traffic(ctx, func(up, down int64) {
				c.push(func(st *ConnState) {
					if st.State == "connected" {
						if down > 0 {
							lastDown.Store(time.Now().Unix())
						}
						st.Up, st.Down = up, down
						st.TotalUp += up
						st.TotalDown += down
					}
				})
			})
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}()
	// crash watcher
	go func() {
		select {
		case <-ctx.Done():
		case <-p.Done():
			c.mu.Lock()
			same := c.gen == gen && c.proc == p
			c.mu.Unlock()
			if same {
				c.logf("sing-box exited unexpectedly:\n%s", p.Tail())
				c.Disconnect()
				c.push(func(st *ConnState) { st.State = "error"; st.Error = "sing-box exited unexpectedly (see Logs)" })
			}
		}
	}()
	return nil
}

// Disconnect stops the connection and restores the system proxy.
func (c *Connector) Disconnect() {
	c.mu.Lock()
	p, cancel := c.proc, c.cancel
	c.proc, c.cancel = nil, nil
	c.live = nil
	c.gen++
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if p != nil {
		p.Stop()
		c.logf("disconnected")
	}
	var rs RuntimeState
	if c.Store.Load(runtimeFile, &rs) && rs.SysProxySet {
		_ = RestoreSystemProxy(rs.Backup)
		_ = c.Store.Save(runtimeFile, RuntimeState{})
	}
	c.push(func(st *ConnState) {
		mode, port := st.Mode, st.Port
		*st = ConnState{State: "disconnected", Mode: mode, Port: port}
	})
}

// ProxyURL returns the local proxy URL if connected, else "".
func (c *Connector) ProxyURL() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.proc == nil || c.st.State != "connected" {
		return ""
	}
	return fmt.Sprintf("http://127.0.0.1:%d", c.st.Port)
}
