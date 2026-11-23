package core

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// SettingsVersion bumps when defaults change in a way old saved settings should pick up.
const SettingsVersion = 6

// Settings are user-tunable knobs (persisted).
type Settings struct {
	Ver             int    `json:"ver"`
	TCPConcurrency  int    `json:"tcpConcurrency"`  // stage 1 parallel dials
	TCPTimeoutMs    int    `json:"tcpTimeoutMs"`    // stage 1 dial timeout
	DelayTimeoutMs  int    `json:"delayTimeoutMs"`  // stage 2 per-request timeout
	InFlight        int    `json:"inFlight"`        // stage 2 servers tested at once (total, across processes)
	BatchSize       int    `json:"batchSize"`       // outbounds per sing-box process
	ParallelBatches int    `json:"parallelBatches"` // sing-box processes alive at once in stage 2
	Rounds          int    `json:"rounds"`          // stage 2 warm requests after the cold one
	TestURL         string `json:"testUrl"`
	ConfirmURL      string `json:"confirmUrl"` // "" disables the confirm pass
	MaxDeep         int    `json:"maxDeep"`    // max survivors that get exit IP + clean check
	SpeedBytes      int    `json:"speedBytes"` // per-server sample for the on-demand speed tests
	SpeedTimeoutSec int    `json:"speedTimeoutSec"`
	FraudCheck      bool   `json:"fraudCheck"`
	Port            int    `json:"port"`
	Mode            string `json:"mode"` // tun | proxy
	SystemProxy     bool   `json:"systemProxy"`
	AllowLAN        bool   `json:"allowLan"`
	TunnelDNS       bool   `json:"tunnelDns"` // in-app DNS: DoH through the tunnel (+ hijack in TUN)
	RemoteDNS       string `json:"remoteDns"`
	AutoConnect     bool   `json:"autoConnectAfterTest"`
	IpapiIsKey      string `json:"ipapiIsKey"`      // optional free key: unlocks VPN/proxy/abuser flags
	ProxyCheckKey   string `json:"proxyCheckKey"`   // optional free key: raises the daily limit
	Layout          string `json:"layout"`          // compact | full (last chosen UI layout)
	AutoUpdateCheck bool   `json:"autoUpdateCheck"` // check for app updates on startup + every 15 min (never downloads)
	TLSFragment     bool   `json:"tlsFragment"`     // split the TLS ClientHello (beats SNI filtering); tests and connections

	// OpenVPN section (Windows only; ignored by Android)
	Section         string `json:"section"`         // xray | openvpn (last chosen section)
	OvpnDriver      string `json:"ovpnDriver"`      // auto (tap-windows6) | dco (ovpn-dco when the server allows AEAD)
	OvpnTimeoutMs   int    `json:"ovpnTimeoutMs"`   // handshake probe timeout
	OvpnConcurrency int    `json:"ovpnConcurrency"` // probes in flight
	OvpnMaxAgeMin   int    `json:"ovpnMaxAgeMin"`   // re-download server lists older than this on "Test all"
	OvpnLegacyTLS   bool   `json:"ovpnLegacyTls"`   // tls-cipher DEFAULT:@SECLEVEL=0 for old (VPN Gate / CBC) servers

	// Connectivity features (1.4.0). All off by default; each is the user's choice.
	WarpChain        bool   `json:"warpChain"`        // server -> Cloudflare WARP -> internet (clean Cloudflare exit IP)
	WarpEndpoint     string `json:"warpEndpoint"`     // WARP peer host:port ("" = 162.159.192.1:2408)
	WarpFallback     bool   `json:"warpFallback"`     // if WARP does not come up through a server, stay connected without it
	CleanIP          bool   `json:"cleanIp"`          // point Cloudflare-fronted configs at scanned/custom clean edge IPs
	CleanIPList      string `json:"cleanIpList"`      // user's own edge IPs (used before scanned ones)
	CleanIPSample    int    `json:"cleanIpSample"`    // edge IPs probed per scan
	CleanIPUse       int    `json:"cleanIpUse"`       // how many of the best IPs to spread configs over
	Failover         bool   `json:"failover"`         // switch to a backup server when the live one stops answering
	FailoverPool     int    `json:"failoverPool"`     // backups kept ready (best tested servers)
	FailoverCheckSec int    `json:"failoverCheckSec"` // health check interval (skipped while traffic is flowing)
	IranDirect       bool   `json:"iranDirect"`       // Iranian domains + IPs bypass the VPN
	DirectDomains    string `json:"directDomains"`    // extra domains that bypass the VPN
}

// TestURLChoices are offered in the UI.
var TestURLChoices = []string{"https://www.gstatic.com/generate_204", "http://cp.cloudflare.com/generate_204"}

// DefaultSettings returns sane defaults.
func DefaultSettings() Settings {
	return Settings{
		Ver: SettingsVersion, TCPConcurrency: 256, TCPTimeoutMs: 2500, DelayTimeoutMs: 5000, InFlight: 24, BatchSize: 200,
		ParallelBatches: 2, Rounds: 2, TestURL: "https://www.gstatic.com/generate_204",
		ConfirmURL: "https://cp.cloudflare.com/generate_204", MaxDeep: 60,
		SpeedBytes: 512 * 1024, SpeedTimeoutSec: 8, FraudCheck: true, Port: 10809, Mode: "tun",
		TunnelDNS: true, RemoteDNS: "1.1.1.1", Layout: "compact", AutoUpdateCheck: true,
		Section: "xray", OvpnDriver: "auto", OvpnTimeoutMs: 3500, OvpnConcurrency: 32, OvpnMaxAgeMin: 30, OvpnLegacyTLS: true,
		WarpFallback: true, CleanIPSample: 200, CleanIPUse: 5, FailoverPool: 5, FailoverCheckSec: 45,
	}
}

// Migrate upgrades settings saved by an older version (Ver < SettingsVersion) to the new defaults
// for the knobs whose meaning or default changed. Call before Normalize.
func (s *Settings) Migrate() {
	if s.Ver >= SettingsVersion {
		return
	}
	d := DefaultSettings()
	if s.Ver < 2 {
		// v2: warm-latency tester with a global in-flight cap, smaller deep stage and speed samples
		s.InFlight, s.ParallelBatches = d.InFlight, d.ParallelBatches
		s.SpeedBytes, s.TunnelDNS = d.SpeedBytes, true
		if s.Rounds <= 0 || s.Rounds > 5 {
			s.Rounds = d.Rounds
		}
	}
	if s.Ver < 3 {
		// v3: deep check on the best 60, compact layout by default
		s.MaxDeep, s.Layout = d.MaxDeep, d.Layout
	}
	if s.Ver < 4 {
		// v4: in-app update check (on by default; only checks, never downloads on its own)
		s.AutoUpdateCheck = d.AutoUpdateCheck
	}
	if s.Ver < 5 {
		// v5: OpenVPN section
		s.Section, s.OvpnDriver, s.OvpnLegacyTLS = d.Section, d.OvpnDriver, d.OvpnLegacyTLS
		s.OvpnTimeoutMs, s.OvpnConcurrency, s.OvpnMaxAgeMin = d.OvpnTimeoutMs, d.OvpnConcurrency, d.OvpnMaxAgeMin
	}
	if s.Ver < 6 {
		// v6: connectivity features (all start off; only their knobs get defaults)
		s.WarpFallback, s.CleanIPSample, s.CleanIPUse = d.WarpFallback, d.CleanIPSample, d.CleanIPUse
		s.FailoverPool, s.FailoverCheckSec = d.FailoverPool, d.FailoverCheckSec
	}
	s.Ver = SettingsVersion
}

// Normalize fills zero values with defaults.
func (s *Settings) Normalize() {
	d := DefaultSettings()
	if s.TCPConcurrency <= 0 {
		s.TCPConcurrency = d.TCPConcurrency
	}
	if s.TCPTimeoutMs <= 0 {
		s.TCPTimeoutMs = d.TCPTimeoutMs
	}
	if s.DelayTimeoutMs <= 0 {
		s.DelayTimeoutMs = d.DelayTimeoutMs
	}
	if s.InFlight <= 0 {
		s.InFlight = d.InFlight
	}
	if s.BatchSize <= 0 {
		s.BatchSize = d.BatchSize
	}
	if s.ParallelBatches <= 0 {
		s.ParallelBatches = d.ParallelBatches
	}
	if s.Rounds <= 0 {
		s.Rounds = d.Rounds
	}
	if s.Rounds > 5 {
		s.Rounds = 5
	}
	if s.TestURL == "" {
		s.TestURL = d.TestURL
	}
	if s.MaxDeep <= 0 {
		s.MaxDeep = d.MaxDeep
	}
	if s.SpeedBytes <= 0 {
		s.SpeedBytes = d.SpeedBytes
	}
	if s.SpeedTimeoutSec <= 0 {
		s.SpeedTimeoutSec = d.SpeedTimeoutSec
	}
	if s.Port <= 0 || s.Port > 65535 {
		s.Port = d.Port
	}
	if s.Mode != "proxy" {
		s.Mode = "tun"
	}
	if s.RemoteDNS == "" {
		s.RemoteDNS = d.RemoteDNS
	}
	if s.Layout != "full" {
		s.Layout = "compact"
	}
	if s.Section != "openvpn" {
		s.Section = "xray"
	}
	if s.OvpnDriver != "dco" {
		s.OvpnDriver = "auto"
	}
	if s.OvpnTimeoutMs < 500 || s.OvpnTimeoutMs > 20000 {
		s.OvpnTimeoutMs = d.OvpnTimeoutMs
	}
	if s.OvpnConcurrency <= 0 || s.OvpnConcurrency > 256 {
		s.OvpnConcurrency = d.OvpnConcurrency
	}
	if s.OvpnMaxAgeMin <= 0 {
		s.OvpnMaxAgeMin = d.OvpnMaxAgeMin
	}
	if s.CleanIPSample <= 0 {
		s.CleanIPSample = d.CleanIPSample
	}
	if s.CleanIPSample > 2000 {
		s.CleanIPSample = 2000
	}
	if s.CleanIPUse <= 0 || s.CleanIPUse > 30 {
		s.CleanIPUse = d.CleanIPUse
	}
	if s.FailoverPool <= 0 || s.FailoverPool > 20 {
		s.FailoverPool = d.FailoverPool
	}
	if s.FailoverCheckSec < 10 || s.FailoverCheckSec > 600 {
		s.FailoverCheckSec = d.FailoverCheckSec
	}
	s.WarpEndpoint = strings.TrimSpace(s.WarpEndpoint)
	s.Ver = SettingsVersion
}

// Result is one tested server.
type Result struct {
	Node
	TCPMs       int        `json:"tcpMs"`
	Delays      []int      `json:"delays"` // warm request times (ms)
	Delay       int        `json:"delay"`  // latency = best warm request (comparable to v2rayN real delay)
	ColdMs      int        `json:"coldMs"` // first request incl. proxy + TLS handshake
	Reused      int        `json:"reused"` // warm requests that really reused the tunnel
	Confirmed   bool       `json:"confirmed"`
	ExitIP      string     `json:"exitIp"`
	Country     string     `json:"country"`
	CC          string     `json:"cc"`
	ISP         string     `json:"isp"`
	Org         string     `json:"org"`
	AS          string     `json:"as"`
	SpeedTested bool       `json:"speedTested"`
	SpeedKBps   float64    `json:"speedKBps"`
	SpeedErr    string     `json:"speedErr,omitempty"`
	Clean       int        `json:"clean"` // 0..100, -1 unknown
	CleanLabel  string     `json:"cleanLabel"`
	Fraud       *FraudInfo `json:"fraud,omitempty"`
	Stage       int        `json:"stage"`
	TestedAt    int64      `json:"testedAt"`
}

// Progress is streamed to the UI.
type Progress struct {
	Stage   string  `json:"stage"` // fetch|parse|tcp|real|exit|fraud|speed|done|error
	Done    int     `json:"done"`
	Total   int     `json:"total"`
	Alive   int     `json:"alive"`
	Elapsed float64 `json:"elapsed"`
	Message string  `json:"message"`
	Bytes   int64   `json:"bytes"` // estimated data used by this run so far
}

// Tester runs the pipeline.
type Tester struct {
	SB       Engine
	S        Settings
	Emit     func(Progress)
	OnResult func(*Result)
	Log      func(string)
	Meter    *Meter // created by Run if nil; callers may pre-load it with subscription bytes

	stageStart time.Time
}

func (t *Tester) emit(p Progress) {
	if t.Emit != nil {
		p.Elapsed = time.Since(t.stageStart).Seconds()
		p.Bytes = t.Meter.Total()
		t.Emit(p)
	}
}

func (t *Tester) logf(f string, a ...any) {
	if t.Log != nil {
		t.Log(fmt.Sprintf(f, a...))
	}
}

// throttled emitter: at most every 100ms, always the last one.
type throttle struct {
	mu   sync.Mutex
	last time.Time
	fn   func()
}

func (th *throttle) tick(force bool) {
	th.mu.Lock()
	defer th.mu.Unlock()
	if force || time.Since(th.last) > 100*time.Millisecond {
		th.last = time.Now()
		th.fn()
	}
}

// StageCounts summarizes a run (for the headless harness and logs).
type StageCounts struct {
	Input        int             `json:"input"`
	Stage1Alive  int             `json:"stage1Alive"`
	Stage1Time   time.Duration   `json:"stage1Time"`
	Invalid      int             `json:"invalid"`
	Stage2Work   int             `json:"stage2Working"`
	Stage2Time   time.Duration   `json:"stage2Time"`
	Stage3Exit   int             `json:"stage3Exit"`
	Stage3Time   time.Duration   `json:"stage3Time"` // exit + clean check
	Fraud        int             `json:"fraudScored"`
	AliveIDs     map[string]bool `json:"-"`            // servers that passed stage 1
	Bytes        int64           `json:"bytes"`        // estimated total data used
	PayloadBytes int64           `json:"payloadBytes"` // exact bytes through our clients (+ subscription bodies)
	Tunnels      int64           `json:"tunnels"`
}

// Run executes the stages on nodes and returns working results sorted by latency.
func (t *Tester) Run(ctx context.Context, nodes []*Node) ([]*Result, StageCounts) {
	t.S.Normalize()
	SetTLSFragment(t.S.TLSFragment)
	if t.Meter == nil {
		t.Meter = &Meter{}
	}
	var sc StageCounts
	sc.Input = len(nodes)
	fill := func() StageCounts {
		sc.Bytes, sc.PayloadBytes, sc.Tunnels = t.Meter.Total(), t.Meter.Payload(), t.Meter.Tunnels()
		return sc
	}

	t.stageStart = time.Now()
	alive := t.stage1(ctx, nodes)
	sc.Stage1Alive = len(alive)
	sc.AliveIDs = map[string]bool{}
	for _, r := range alive {
		sc.AliveIDs[r.ID] = true
	}
	sc.Stage1Time = time.Since(t.stageStart)
	t.logf("Stage 1: %d/%d alive in %s", len(alive), len(nodes), sc.Stage1Time.Round(time.Millisecond))
	if ctx.Err() != nil {
		return nil, fill()
	}

	t.stageStart = time.Now()
	working, invalid := t.stage2(ctx, alive)
	sc.Invalid = invalid
	sc.Stage2Work = len(working)
	sc.Stage2Time = time.Since(t.stageStart)
	t.logf("Stage 2: %d working of %d (%d rejected by sing-box) in %s", len(working), len(alive), invalid, sc.Stage2Time.Round(time.Millisecond))
	sort.SliceStable(working, func(i, j int) bool { return working[i].Delay < working[j].Delay })
	if ctx.Err() != nil {
		return working, fill()
	}

	t.stageStart = time.Now()
	t.stage34(ctx, working, &sc)
	t.logf("Stage 3/4: exit info for %d, clean score for %d in %s; data used ~%s",
		sc.Stage3Exit, sc.Fraud, sc.Stage3Time.Round(time.Millisecond), FmtMB(t.Meter.Total()))
	return working, fill()
}

// FmtMB formats bytes as "12.3 MB".
func FmtMB(b int64) string { return fmt.Sprintf("%.1f MB", float64(b)/1e6) }

// ---------------- Stage 1 ----------------

type hostRes struct {
	once sync.Once
	ips  []net.IP
	err  error
}

type endpoint struct {
	host  string
	port  int
	nodes []*Result
}

func (t *Tester) stage1(ctx context.Context, nodes []*Node) []*Result {
	var hosts sync.Map
	resolve := func(h string) ([]net.IP, error) {
		v, _ := hosts.LoadOrStore(h, &hostRes{})
		hr := v.(*hostRes)
		hr.once.Do(func() {
			if ip := net.ParseIP(h); ip != nil {
				hr.ips = []net.IP{ip}
				return
			}
			c, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			addrs, err := net.DefaultResolver.LookupIPAddr(c, h)
			if err != nil {
				hr.err = err
				return
			}
			var v4, v6 []net.IP
			for _, a := range addrs {
				if a.IP.To4() != nil {
					v4 = append(v4, a.IP)
				} else {
					v6 = append(v6, a.IP)
				}
			}
			hr.ips = append(v4, v6...)
			if len(hr.ips) == 0 {
				hr.err = fmt.Errorf("no address")
			}
		})
		return hr.ips, hr.err
	}

	eps := map[string]*endpoint{}
	var order []string
	var udp []*Result
	for _, n := range nodes {
		r := &Result{Node: *n, Clean: -1}
		if n.UDP {
			udp = append(udp, r)
			continue
		}
		k := net.JoinHostPort(strings.ToLower(n.Server), strconv.Itoa(n.Port))
		ep, ok := eps[k]
		if !ok {
			ep = &endpoint{host: n.Server, port: n.Port}
			eps[k] = ep
			order = append(order, k)
		}
		ep.nodes = append(ep.nodes, r)
	}
	total := len(order) + len(udp)
	var done, aliveN int64
	var mu sync.Mutex
	var alive []*Result
	th := &throttle{fn: func() {
		t.emit(Progress{Stage: "tcp", Done: int(atomic.LoadInt64(&done)), Total: total, Alive: int(atomic.LoadInt64(&aliveN))})
	}}
	th.tick(true)

	sem := make(chan struct{}, t.S.TCPConcurrency)
	var wg sync.WaitGroup
	timeout := time.Duration(t.S.TCPTimeoutMs) * time.Millisecond
	for _, k := range order {
		ep := eps[k]
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(ep *endpoint) {
			defer func() { <-sem; wg.Done(); atomic.AddInt64(&done, 1); th.tick(false) }()
			ips, err := resolve(ep.host)
			if err != nil || ctx.Err() != nil {
				return
			}
			d := net.Dialer{Timeout: timeout}
			for i, ip := range ips {
				if i >= 2 {
					break
				}
				st := time.Now()
				t.Meter.AddEstimate(240) // SYN, SYN-ACK, ACK, FIN/RST
				c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(ep.port)))
				if err != nil {
					continue
				}
				ms := int(time.Since(st).Milliseconds())
				c.Close()
				mu.Lock()
				for _, r := range ep.nodes {
					r.TCPMs = ms
					r.Stage = 1
					alive = append(alive, r)
				}
				mu.Unlock()
				atomic.AddInt64(&aliveN, int64(len(ep.nodes)))
				return
			}
		}(ep)
	}
	// UDP protocols: only check that the host resolves
	for _, r := range udp {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(r *Result) {
			defer func() { <-sem; wg.Done(); atomic.AddInt64(&done, 1); th.tick(false) }()
			if _, err := resolve(r.Server); err == nil {
				r.Stage = 1
				mu.Lock()
				alive = append(alive, r)
				mu.Unlock()
				atomic.AddInt64(&aliveN, 1)
			}
		}(r)
	}
	wg.Wait()
	th.tick(true)
	// test fastest TCP endpoints first so good results show up early in stage 2
	sort.SliceStable(alive, func(i, j int) bool {
		a, b := alive[i].TCPMs, alive[j].TCPMs
		if a == 0 {
			a = 900
		}
		if b == 0 {
			b = 900
		}
		return a < b
	})
	return alive
}

// ---------------- Stage 2 ----------------

type tagged struct {
	tag string
	r   *Result
	ob  map[string]any
}

func (t *Tester) validate(ctx context.Context, items []tagged, depth int) (good []tagged, bad int) {
	if len(items) == 0 || ctx.Err() != nil {
		return nil, 0
	}
	for attempt := 0; attempt < 6; attempt++ {
		obs := make([]map[string]any, len(items))
		for i, it := range items {
			obs[i] = it.ob
		}
		err := t.SB.Check(ctx, TestConfig(obs, 9, "x", t.S.TunnelDNS))
		if err == nil {
			return items, bad
		}
		if ctx.Err() != nil {
			return nil, bad
		}
		idx := BadOutboundIndex(err.Error())
		if idx < 0 || idx >= len(items) {
			break
		}
		t.logf("sing-box rejected %s (%s): %s", items[idx].r.Name, items[idx].r.Proto, firstLine(err.Error()))
		items = append(items[:idx:idx], items[idx+1:]...)
		bad++
		if len(items) == 0 {
			return nil, bad
		}
	}
	// fall back to bisection
	if len(items) == 1 {
		return nil, bad + 1
	}
	mid := len(items) / 2
	g1, b1 := t.validate(ctx, items[:mid:mid], depth+1)
	g2, b2 := t.validate(ctx, items[mid:], depth+1)
	return append(g1, g2...), bad + b1 + b2
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// startBatch starts one sing-box for the items (one mixed inbound per outbound), dropping
// outbounds that crash it at runtime. Returns the process and each kept item's inbound port.
func (t *Tester) startBatch(ctx context.Context, items []tagged) (Instance, []tagged, []int, int, error) {
	dropped := 0
	for attempt := 0; attempt < 10 && len(items) > 0; attempt++ {
		ports, err := FreePorts(len(items) + 1)
		if err != nil {
			return nil, nil, nil, dropped, err
		}
		apiPort := ports[len(items)]
		secret := randHex(8)
		obs := make([]map[string]any, len(items))
		for i, it := range items {
			obs[i] = it.ob
		}
		p, err := t.SB.Start(MultiInboundConfig(obs, ports[:len(items)], apiPort, secret, t.S.TunnelDNS), apiPort, secret, nil)
		if err != nil {
			return nil, nil, nil, dropped, err
		}
		if err = p.WaitReady(ctx, 15*time.Second); err == nil {
			return p, items, ports[:len(items)], dropped, nil
		}
		p.Stop()
		if ctx.Err() != nil {
			return nil, nil, nil, dropped, ctx.Err()
		}
		msg := err.Error()
		if strings.Contains(msg, "address already in use") || strings.Contains(msg, "Only one usage of each socket address") {
			continue // a reserved port got taken meanwhile: retry with fresh ports
		}
		tag := BadOutboundTag(msg)
		idx := -1
		for i, it := range items {
			if it.tag == tag {
				idx = i
			}
		}
		if idx < 0 {
			idx = BadOutboundIndex(msg)
		}
		if idx >= 0 && idx < len(items) {
			t.logf("sing-box failed to start with %s: %s", items[idx].r.Name, firstLine(msg))
			items = append(items[:idx:idx], items[idx+1:]...)
			dropped++
			continue
		}
		return nil, nil, nil, dropped, fmt.Errorf("batch start: %s", firstLine(msg))
	}
	return nil, nil, nil, dropped, fmt.Errorf("batch start failed repeatedly")
}

func median(v []int) int {
	s := append([]int{}, v...)
	sort.Ints(s)
	n := len(s)
	if n == 0 {
		return 0
	}
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// ---------------- Stage 2 ----------------
// Every outbound gets its own mixed inbound; our own Go client talks SOCKS5 to it with
// keep-alive: request 1 is cold (proxy handshake + TLS), the next Rounds requests reuse
// the warm tunnel. Latency = best warm request, like v2rayN's real delay.

func (t *Tester) stage2(ctx context.Context, alive []*Result) ([]*Result, int) {
	total := len(alive)
	var done, working, invalid int64
	th := &throttle{fn: func() {
		t.emit(Progress{Stage: "real", Done: int(atomic.LoadInt64(&done)), Total: total, Alive: int(atomic.LoadInt64(&working)),
			Message: fmt.Sprintf("%d rejected", atomic.LoadInt64(&invalid))})
	}}
	th.tick(true)

	var batches [][]tagged
	for i := 0; i < len(alive); i += t.S.BatchSize {
		end := i + t.S.BatchSize
		if end > len(alive) {
			end = len(alive)
		}
		var b []tagged
		for j := i; j < end; j++ {
			tag := "n" + strconv.Itoa(j)
			b = append(b, tagged{tag: tag, r: alive[j], ob: CloneOutbound(&alive[j].Node, tag)})
		}
		batches = append(batches, b)
	}

	procSem := make(chan struct{}, t.S.ParallelBatches)
	inflight := make(chan struct{}, t.S.InFlight) // global: total servers under test at once
	timeout := time.Duration(t.S.DelayTimeoutMs) * time.Millisecond
	var mu sync.Mutex
	var out []*Result
	var wg sync.WaitGroup

	// heartbeat: keep the elapsed counter moving even while all tests wait on timeouts
	hbDone := make(chan struct{})
	go func() {
		tk := time.NewTicker(time.Second)
		defer tk.Stop()
		for {
			select {
			case <-hbDone:
				return
			case <-tk.C:
				th.tick(false)
			}
		}
	}()
	defer close(hbDone)

	for _, b := range batches {
		if ctx.Err() != nil {
			break
		}
		select {
		case procSem <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(items []tagged) {
			defer func() { <-procSem; wg.Done() }()
			n0 := len(items)
			items, bad := t.validate(ctx, items, 0)
			atomic.AddInt64(&invalid, int64(bad))
			atomic.AddInt64(&done, int64(n0-len(items)))
			th.tick(false)
			if len(items) == 0 || ctx.Err() != nil {
				return
			}
			n1 := len(items)
			p, items, ports, dropped, err := t.startBatch(ctx, items)
			atomic.AddInt64(&invalid, int64(dropped))
			if err != nil {
				t.logf("stage 2 batch failed: %v", err)
				atomic.AddInt64(&done, int64(n1))
				th.tick(false)
				return
			}
			atomic.AddInt64(&done, int64(n1-len(items)))
			defer p.Stop()

			var bwg sync.WaitGroup
			for i, it := range items {
				it, port := it, ports[i]
				bwg.Add(1)
				go func() {
					defer bwg.Done()
					defer func() { atomic.AddInt64(&done, 1); th.tick(false) }()
					select {
					case inflight <- struct{}{}:
					case <-ctx.Done():
						return
					}
					defer func() { <-inflight }()
					c := proxyClient(t.Meter, port, tunnelOverhead(it.ob), timeout+time.Second)
					defer closeClient(c)
					pr, err := ProbeLatency(ctx, c, t.S.TestURL, t.S.Rounds, timeout)
					if err != nil {
						return // dead or flaky: drop
					}
					if t.S.ConfirmURL != "" {
						// a different host needs its own tunnel; the warm sing-box process is reused
						if _, _, err := timedGet(ctx, c, t.S.ConfirmURL, timeout); err != nil {
							return
						}
						it.r.Confirmed = true
					}
					it.r.ColdMs, it.r.Delays, it.r.Delay, it.r.Reused = pr.Cold, pr.Warm, pr.Best, pr.Reused
					it.r.Stage = 2
					it.r.TestedAt = time.Now().Unix()
					mu.Lock()
					out = append(out, it.r)
					mu.Unlock()
					atomic.AddInt64(&working, 1)
					if t.OnResult != nil {
						t.OnResult(it.r)
					}
				}()
			}
			bwg.Wait()
		}(b)
	}
	wg.Wait()
	th.tick(true)
	return out, int(invalid)
}

// ---------------- Stage 3 (exit IP) + 4 (clean score) ----------------

func (t *Tester) stage34(ctx context.Context, working []*Result, sc *StageCounts) {
	deep := working
	if len(deep) > t.S.MaxDeep {
		deep = deep[:t.S.MaxDeep]
	}
	if len(deep) == 0 {
		t.emit(Progress{Stage: "exit", Done: 0, Total: 0})
		t.emit(Progress{Stage: "fraud", Done: 0, Total: 0})
		return
	}
	ports, err := FreePorts(len(deep) + 1)
	if err != nil {
		t.logf("stage 3: %v", err)
		return
	}
	apiPort := ports[len(ports)-1]
	secret := randHex(8)
	var obs []map[string]any
	for i, r := range deep {
		obs = append(obs, CloneOutbound(&r.Node, "d"+strconv.Itoa(i)))
	}
	p, err := t.SB.Start(MultiInboundConfig(obs, ports[:len(deep)], apiPort, secret, t.S.TunnelDNS), apiPort, secret, nil)
	if err != nil {
		t.logf("stage 3 start: %v", err)
		return
	}
	defer p.Stop()
	if err := p.WaitReady(ctx, 15*time.Second); err != nil {
		t.logf("stage 3 not ready: %v", err)
		return
	}
	clients := make([]*http.Client, len(deep))
	for i := range deep {
		clients[i] = proxyClient(t.Meter, ports[i], tunnelOverhead(obs[i]), 10*time.Second)
		defer closeClient(clients[i])
	}

	total := len(deep)
	var exitDone, exitOK, fraudDone, fraudClean int64
	thE := &throttle{fn: func() {
		t.emit(Progress{Stage: "exit", Done: int(atomic.LoadInt64(&exitDone)), Total: total, Alive: int(atomic.LoadInt64(&exitOK))})
	}}
	fraudTotal := total
	if !t.S.FraudCheck {
		fraudTotal = 0
	}
	thF := &throttle{fn: func() {
		t.emit(Progress{Stage: "fraud", Done: int(atomic.LoadInt64(&fraudDone)), Total: fraudTotal, Alive: int(atomic.LoadInt64(&fraudClean))})
	}}
	thE.tick(true)
	thF.tick(true)

	// one fraud lookup per exit IP (many free servers share an exit); failures are retried by the next server
	type fraudEntry struct {
		mu sync.Mutex
		fi *FraudInfo
	}
	var fraudCache sync.Map
	keys := FraudKeys{IpapiIs: t.S.IpapiIsKey, ProxyCheck: t.S.ProxyCheckKey}
	lookupFraud := func(client *http.Client, ip string, ipa *IPAPI) *FraudInfo {
		if ip == "" {
			return CheckFraud(ctx, client, ip, ipa, keys)
		}
		v, _ := fraudCache.LoadOrStore(ip, &fraudEntry{})
		e := v.(*fraudEntry)
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.fi != nil && e.fi.Sources > 0 {
			return e.fi
		}
		fi := CheckFraud(ctx, client, ip, ipa, keys)
		if e.fi == nil || fi.Sources > e.fi.Sources {
			e.fi = fi
		}
		return e.fi
	}

	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, r := range deep {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(r *Result, client *http.Client) {
			defer func() { <-sem; wg.Done() }()
			ipa, err := queryIPAPI(ctx, client)
			if err == nil {
				r.ExitIP, r.Country, r.CC, r.ISP, r.Org, r.AS = ipa.Query, ipa.Country, ipa.CountryCode, ipa.ISP, ipa.Org, ipa.AS
			} else if ip, cc, err2 := cfTrace(ctx, client); err2 == nil {
				r.ExitIP, r.CC = ip, cc
			}
			if r.ExitIP != "" {
				r.Stage = 3
				atomic.AddInt64(&exitOK, 1)
			}
			atomic.AddInt64(&exitDone, 1)
			thE.tick(false)
			if t.OnResult != nil {
				t.OnResult(r)
			}
			if t.S.FraudCheck && ctx.Err() == nil {
				fi := lookupFraud(client, r.ExitIP, ipa)
				r.Fraud = fi
				r.Clean, r.CleanLabel = fi.Score, fi.Label
				if r.Stage < 4 && fi.Sources > 0 {
					r.Stage = 4
				}
				if fi.Label == "Clean" {
					atomic.AddInt64(&fraudClean, 1)
				}
				atomic.AddInt64(&fraudDone, 1)
				thF.tick(false)
				if t.OnResult != nil {
					t.OnResult(r)
				}
			}
		}(r, clients[i])
	}
	wg.Wait()
	thE.tick(true)
	thF.tick(true)
	sc.Stage3Exit = int(exitOK)
	sc.Fraud = int(fraudDone)
	sc.Stage3Time = time.Since(t.stageStart)

}

func cfTrace(ctx context.Context, c *http.Client) (ip, cc string, err error) {
	body, err := get(ctx, c, "https://www.cloudflare.com/cdn-cgi/trace")
	if err != nil {
		return "", "", err
	}
	for _, l := range strings.Split(string(body), "\n") {
		if strings.HasPrefix(l, "ip=") {
			ip = strings.TrimPrefix(l, "ip=")
		}
		if strings.HasPrefix(l, "loc=") {
			cc = strings.TrimPrefix(l, "loc=")
		}
	}
	if ip == "" {
		return "", "", fmt.Errorf("no ip in trace")
	}
	return
}
