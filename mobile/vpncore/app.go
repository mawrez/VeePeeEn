// Package vpncore is the Go side of VeePeeEn for Android: the shared VeePeeEn core (subscriptions,
// parser, tester, fraud check) plus sing-box running in-process. Kotlin talks to it through a tiny
// gomobile API: Init, Call (JSON in / JSON out), ConnectVPN / DisconnectVPN, and an EventSink.
package vpncore

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sagernet/sing-box/adapter"

	"veepeeen/core"
)

// AppVersion is shown in the UI.
const AppVersion = "1.4.2-android"

// EventSink receives events (name + JSON payload) on Go goroutines; Kotlin posts them to the UI.
// Names: progress, results, subs, conn, log, test:start, test:done, speed, speed:error, cleanscan, cleanips, warp.
type EventSink interface {
	OnEvent(name string, data string)
}

type app struct {
	store   *core.Store
	testEng *inprocEngine
	vpnEng  *inprocEngine
	conn    *core.Connector
	sink    EventSink

	tbMu sync.Mutex
	tb   TunBuilder

	mu       sync.Mutex
	settings core.Settings
	subs     []core.Subscription
	results  []*core.Result

	testMu     sync.Mutex
	testCancel context.CancelFunc
	testing    bool

	logMu sync.Mutex
	logs  []string

	pendMu  sync.Mutex
	pending map[string]core.Result

	speedMu     sync.Mutex
	speedCancel context.CancelFunc
	speedLast   core.SpeedProgress

	feat *core.Features
}

var (
	theApp    *app
	initMu    sync.Mutex
	connMu    sync.Mutex
	errNoInit = fmt.Errorf("vpncore not initialised")
)

// mobileDefaults tunes the desktop defaults for a phone (everything runs in one process).
func mobileDefaults(s *core.Settings) {
	if s.TCPConcurrency > 128 {
		s.TCPConcurrency = 128
	}
	if s.BatchSize > 100 {
		s.BatchSize = 100
	}
	if runtime.GOARCH == "arm" || runtime.GOARCH == "386" {
		// 32-bit phones: small address space and usually little RAM, so keep fewer
		// sing-box outbounds and probes alive at once.
		if s.TCPConcurrency > 64 {
			s.TCPConcurrency = 64
		}
		if s.BatchSize > 50 {
			s.BatchSize = 50
		}
		if s.InFlight > 16 {
			s.InFlight = 16
		}
		s.ParallelBatches = 1
	}
	s.Mode, s.SystemProxy, s.AllowLAN, s.Port = "tun", false, false, 10809
	s.AutoConnect = false
}

// Init must be called once (Application.onCreate) with the app's private files dir.
func Init(dataDir string, sink EventSink) error {
	initMu.Lock()
	defer initMu.Unlock()
	if theApp != nil {
		theApp.sink = sink
		return nil
	}
	debug.SetGCPercent(50)
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(dataDir, "tmp")
	_ = os.MkdirAll(tmp, 0o755)
	// A Go panic kills the whole app. Keep its report so the next launch can show it in Logs.
	crashPath := filepath.Join(dataDir, "crash.log")
	prevCrash, _ := os.ReadFile(crashPath)
	if cf, err := os.Create(crashPath); err == nil {
		_ = debug.SetCrashOutput(cf, debug.CrashOptions{})
		cf.Close()
	}
	a := &app{store: &core.Store{Dir: dataDir}, sink: sink, pending: map[string]core.Result{}}
	a.testEng = &inprocEngine{dataDir: dataDir, tmpDir: tmp, platform: func() adapter.PlatformInterface { return &platform{} }}
	a.vpnEng = &inprocEngine{dataDir: dataDir, tmpDir: tmp, platform: func() adapter.PlatformInterface {
		a.tbMu.Lock()
		defer a.tbMu.Unlock()
		return &platform{tb: a.tb}
	}}
	a.conn = &core.Connector{SB: a.vpnEng, Store: a.store, Android: true,
		OnState: func(s core.ConnState) { a.emit("conn", s) },
		OnLog:   func(l string) { a.log("%s", l) },
	}
	a.feat = &core.Features{Store: a.store, Log: func(l string) { a.log("%s", l) }, Emit: a.emit, ProxyURL: a.proxyURL}
	if dir, err := core.EnsureRuleSets(filepath.Join(dataDir, "rules")); err == nil {
		a.conn.RuleDir = dir
	}
	a.conn.Warp = a.feat.Warp
	a.conn.Candidates = func() []*core.Result {
		a.mu.Lock()
		defer a.mu.Unlock()
		return append([]*core.Result{}, a.results...)
	}
	a.settings = core.DefaultSettings()
	a.settings.TCPConcurrency, a.settings.BatchSize = 128, 100
	a.store.Load("settings.json", &a.settings)
	a.settings.Migrate()
	a.settings.Normalize()
	mobileDefaults(&a.settings)
	_ = a.store.Save("settings.json", a.settings)
	if !a.store.Load("subscriptions.json", &a.subs) || len(a.subs) == 0 {
		a.subs = core.DefaultSubscriptions()
		_ = a.store.Save("subscriptions.json", a.subs)
	}
	a.store.Load("results.json", &a.results)
	for _, r := range a.results {
		r.Name = core.StripLeadingFlags(r.Name)
	}
	theApp = a
	a.log("VeePeeEn %s · %s · %s/%s · data in %s", AppVersion, a.testEng.Version(), runtime.GOOS, runtime.GOARCH, dataDir)
	if c := strings.TrimSpace(string(prevCrash)); c != "" {
		if len(c) > 4000 {
			c = c[:4000] + "\n…"
		}
		a.log("The app crashed last time. Crash report:\n%s", c)
		_ = os.WriteFile(filepath.Join(dataDir, "crash-prev.log"), prevCrash, 0o644)
	}
	go a.flushLoop()
	return nil
}

func (a *app) emit(name string, data any) {
	sink := a.sink
	if sink == nil {
		return
	}
	b, err := json.Marshal(data)
	if err != nil {
		return
	}
	sink.OnEvent(name, string(b))
}

func (a *app) log(f string, args ...any) {
	line := time.Now().Format("15:04:05") + "  " + fmt.Sprintf(f, args...)
	a.logMu.Lock()
	a.logs = append(a.logs, line)
	if len(a.logs) > 1500 {
		a.logs = a.logs[len(a.logs)-1500:]
	}
	a.logMu.Unlock()
	a.emit("log", line)
}

func (a *app) flushLoop() {
	t := time.NewTicker(250 * time.Millisecond)
	for range t.C {
		a.pendMu.Lock()
		if len(a.pending) == 0 {
			a.pendMu.Unlock()
			continue
		}
		batch := make([]view, 0, len(a.pending))
		for _, r := range a.pending {
			r := r
			batch = append(batch, toView(&r))
		}
		a.pending = map[string]core.Result{}
		a.pendMu.Unlock()
		a.emit("results", batch)
	}
}

// view is the slim result sent to Kotlin (no outbound JSON).
type view struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Proto       string   `json:"proto"`
	Server      string   `json:"server"`
	Port        int      `json:"port"`
	TCPMs       int      `json:"tcpMs"`
	Delay       int      `json:"delay"`
	ColdMs      int      `json:"coldMs"`
	ExitIP      string   `json:"exitIp"`
	Country     string   `json:"country"`
	CC          string   `json:"cc"`
	ISP         string   `json:"isp"`
	Clean       int      `json:"clean"`
	CleanLabel  string   `json:"cleanLabel"`
	SpeedTested bool     `json:"speedTested"`
	SpeedKBps   float64  `json:"speedKBps"`
	SpeedErr    string   `json:"speedErr,omitempty"`
	Stage       int      `json:"stage"`
	Sources     []string `json:"sources,omitempty"`
}

func toView(r *core.Result) view {
	return view{ID: r.ID, Name: r.Name, Proto: r.Proto, Server: r.Server, Port: r.Port, TCPMs: r.TCPMs,
		Delay: r.Delay, ColdMs: r.ColdMs, ExitIP: r.ExitIP, Country: r.Country, CC: r.CC, ISP: r.ISP,
		Clean: r.Clean, CleanLabel: r.CleanLabel, SpeedTested: r.SpeedTested, SpeedKBps: r.SpeedKBps,
		SpeedErr: r.SpeedErr, Stage: r.Stage, Sources: r.Sources}
}

func views(rs []*core.Result) []view {
	out := make([]view, 0, len(rs))
	for _, r := range rs {
		out = append(out, toView(r))
	}
	return out
}

// ---------------- gomobile API ----------------

// Call runs one UI command. args and the result are JSON.
func Call(method string, args string) (out string, err error) {
	a := theApp
	if a == nil {
		return "", errNoInit
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%s crashed: %v", method, r)
			a.log("%v", err)
		}
	}()
	var in struct {
		URL       string          `json:"url"`
		Name      string          `json:"name"`
		Enabled   bool            `json:"enabled"`
		ID        string          `json:"id"`
		IDs       []string        `json:"ids"`
		OnlyClean bool            `json:"onlyClean"`
		Settings  json.RawMessage `json:"settings"`
		Text      string          `json:"text"`
	}
	if args != "" {
		if err := json.Unmarshal([]byte(args), &in); err != nil {
			return "", fmt.Errorf("bad args: %w", err)
		}
	}
	var res any
	switch method {
	case "state":
		res = a.state()
	case "saveSettings":
		var s core.Settings
		if err := json.Unmarshal(in.Settings, &s); err != nil {
			return "", err
		}
		res = a.saveSettings(s)
	case "resetSettings":
		d := core.DefaultSettings()
		d.TCPConcurrency, d.BatchSize = 128, 100
		res = a.saveSettings(d)
	case "addSub":
		res, err = a.addSub(in.URL, in.Name)
	case "removeSub":
		res = a.removeSub(in.URL)
	case "setSubEnabled":
		res = a.setSubEnabled(in.URL, in.Enabled)
	case "restoreSubs":
		res = a.restoreSubs()
	case "startTest":
		err = a.startTest(nil)
	case "retest":
		err = a.retest()
	case "cancelTest":
		a.cancelTest()
	case "clearResults":
		a.mu.Lock()
		a.results = nil
		a.mu.Unlock()
		_ = a.store.Save("results.json", []*core.Result{})
	case "speedTest":
		err = a.startSpeed(in.IDs)
	case "cancelSpeed":
		a.speedMu.Lock()
		c := a.speedCancel
		a.speedMu.Unlock()
		if c != nil {
			c()
		}
	case "pickBest":
		if b := a.pickBest(); b != nil {
			res = b.ID
		} else {
			res = ""
		}
	case "link":
		if r := a.findResult(in.ID); r != nil {
			res = r.Link
		} else {
			return "", fmt.Errorf("server not found")
		}
	case "detail":
		r := a.findResult(in.ID)
		if r == nil {
			return "", fmt.Errorf("server not found")
		}
		res = r
	case "export":
		res, err = a.export(in.OnlyClean)
	case "setupWarp":
		res, err = a.feat.SetupWarp()
	case "importWarp":
		res, err = a.feat.ImportWarp(in.Text)
	case "resetWarp":
		res = a.feat.ResetWarp()
	case "retryWarp":
		a.mu.Lock()
		fb := a.settings.WarpFallback
		a.mu.Unlock()
		err = a.conn.RetryWarp(fb)
	case "startCleanScan":
		a.mu.Lock()
		s := a.settings
		nodes := core.ResultNodes(a.results)
		a.mu.Unlock()
		conc := 32
		if runtime.GOARCH == "arm" || runtime.GOARCH == "386" {
			conc = 16
		}
		err = a.feat.StartCleanScan(s, nodes, conc)
	case "cancelCleanScan":
		a.feat.CancelCleanScan()
	case "cleanEstimate":
		a.mu.Lock()
		s := a.settings
		a.mu.Unlock()
		res = core.ScanEstimate(s.CleanIPSample + len(core.ParseIPList(s.CleanIPList)))
	case "clearLogs":
		a.logMu.Lock()
		a.logs = nil
		a.logMu.Unlock()
	case "logs":
		a.logMu.Lock()
		res = append([]string{}, a.logs...)
		a.logMu.Unlock()
	default:
		return "", fmt.Errorf("unknown method %q", method)
	}
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(res)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// ConnectVPN connects to the server with this id through the VpnService's TUN (blocking until
// connected or failed). Also serves mixed SOCKS5/HTTP on 127.0.0.1:10809 while connected.
func ConnectVPN(id string, tb TunBuilder) error {
	a := theApp
	if a == nil {
		return errNoInit
	}
	connMu.Lock()
	defer connMu.Unlock()
	if id == "" {
		if b := a.pickBest(); b != nil {
			id = b.ID
		}
	}
	r := a.findResult(id)
	if r == nil {
		return fmt.Errorf("server not found - run a test first")
	}
	a.tbMu.Lock()
	a.tb = tb
	a.tbMu.Unlock()
	a.mu.Lock()
	s := a.settings
	a.mu.Unlock()
	mobileDefaults(&s)
	return a.conn.Connect(r, s)
}

// DisconnectVPN stops the connection (the service then closes the TUN and stops itself).
func DisconnectVPN() {
	a := theApp
	if a == nil {
		return
	}
	connMu.Lock()
	defer connMu.Unlock()
	a.conn.Disconnect()
	a.tbMu.Lock()
	a.tb = nil
	a.tbMu.Unlock()
}

// ConnState returns the connection state JSON.
func ConnState() string {
	a := theApp
	if a == nil {
		return "{}"
	}
	b, _ := json.Marshal(a.conn.State())
	return string(b)
}

// ---------------- state & settings ----------------

type stateView struct {
	Version  string                 `json:"version"`
	SingBox  string                 `json:"singbox"`
	DataDir  string                 `json:"dataDir"`
	Settings core.Settings          `json:"settings"`
	Subs     []core.Subscription    `json:"subs"`
	Results  []view                 `json:"results"`
	Conn     core.ConnState         `json:"conn"`
	Testing  bool                   `json:"testing"`
	Speed    core.SpeedProgress     `json:"speed"`
	Overhead int                    `json:"speedOverhead"`
	Warp     core.WarpInfo          `json:"warp"`
	CleanIPs core.CleanIPState      `json:"cleanIps"`
	Scan     core.CleanScanProgress `json:"cleanScan"`
}

func (a *app) state() stateView {
	a.testMu.Lock()
	testing := a.testing
	a.testMu.Unlock()
	a.speedMu.Lock()
	sp := a.speedLast
	sp.Running = a.speedCancel != nil
	a.speedMu.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	return stateView{Version: AppVersion, SingBox: a.testEng.Version(), DataDir: a.store.Dir, Settings: a.settings,
		Subs: a.subs, Results: views(a.results), Conn: a.conn.State(), Testing: testing, Speed: sp,
		Overhead: core.SpeedOverheadEstimate, Warp: a.feat.WarpInfo(), CleanIPs: a.feat.CleanState(), Scan: a.feat.ScanProgress()}
}

func (a *app) saveSettings(s core.Settings) core.Settings {
	s.Normalize()
	mobileDefaults(&s)
	a.mu.Lock()
	a.settings = s
	a.mu.Unlock()
	_ = a.store.Save("settings.json", s)
	return s
}

// ---------------- subscriptions ----------------

func (a *app) saveSubs() { _ = a.store.Save("subscriptions.json", a.subs) }

func shortName(u string) string {
	p := strings.Split(strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://"), "/")
	if len(p) >= 3 && strings.Contains(p[0], "githubusercontent") {
		return p[1] + "/" + p[2]
	}
	return p[0]
}

func (a *app) addSub(url, name string) ([]core.Subscription, error) {
	url = strings.TrimSpace(url)
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return nil, fmt.Errorf("subscription URL must start with http:// or https://")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.subs {
		if s.URL == url {
			return a.subs, fmt.Errorf("already added")
		}
	}
	if strings.TrimSpace(name) == "" {
		name = shortName(url)
	}
	a.subs = append(a.subs, core.Subscription{URL: url, Name: strings.TrimSpace(name), Enabled: true})
	a.saveSubs()
	return a.subs, nil
}

func (a *app) removeSub(url string) []core.Subscription {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := a.subs[:0]
	for _, s := range a.subs {
		if s.URL != url {
			out = append(out, s)
		}
	}
	a.subs = out
	a.saveSubs()
	return a.subs
}

func (a *app) setSubEnabled(url string, enabled bool) []core.Subscription {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.subs {
		if a.subs[i].URL == url {
			a.subs[i].Enabled = enabled
		}
	}
	a.saveSubs()
	return a.subs
}

func (a *app) restoreSubs() []core.Subscription {
	a.mu.Lock()
	defer a.mu.Unlock()
	have := map[string]bool{}
	for _, s := range a.subs {
		have[s.URL] = true
	}
	for _, d := range core.DefaultSubscriptions() {
		if !have[d.URL] {
			a.subs = append(a.subs, d)
		}
	}
	a.saveSubs()
	return a.subs
}

func (a *app) proxyURL() string {
	st := a.conn.State()
	if st.State != "connected" {
		return ""
	}
	return fmt.Sprintf("http://127.0.0.1:%d", st.Port)
}

func (a *app) fetchSubs(ctx context.Context) ([]core.SourceLinks, int64) {
	a.mu.Lock()
	subs := append([]core.Subscription{}, a.subs...)
	a.mu.Unlock()
	enabled := 0
	for _, s := range subs {
		if s.Enabled {
			enabled++
		}
	}
	proxy := a.proxyURL()
	var done int
	var dmu sync.Mutex
	a.emit("progress", core.Progress{Stage: "fetch", Done: 0, Total: enabled})
	res := core.FetchAll(ctx, subs, proxy, func(i int, r core.FetchResult) {
		dmu.Lock()
		done++
		d := done
		dmu.Unlock()
		if r.Err != nil {
			a.log("subscription %s failed: %v", subs[i].Name, r.Err)
		} else {
			a.log("subscription %s: %d links (via %s)", subs[i].Name, len(r.Links), r.Via)
		}
		a.emit("progress", core.Progress{Stage: "fetch", Done: d, Total: enabled})
	})
	var links []core.SourceLinks
	var nbytes int64
	a.mu.Lock()
	for i, r := range res {
		nbytes += r.Bytes
		if !subs[i].Enabled {
			continue
		}
		for j := range a.subs {
			if a.subs[j].URL != subs[i].URL {
				continue
			}
			a.subs[j].LastFetched = time.Now().Unix()
			if r.Err != nil {
				a.subs[j].LastError = r.Err.Error()
			} else {
				a.subs[j].LastError, a.subs[j].LastCount, a.subs[j].LastVia = "", len(r.Links), r.Via
			}
		}
		links = append(links, core.SourceLinks{Name: subs[i].Name, Links: r.Links})
	}
	a.saveSubs()
	subsNow := append([]core.Subscription{}, a.subs...)
	a.mu.Unlock()
	a.emit("subs", subsNow)
	return links, nbytes
}

// ---------------- testing ----------------

func (a *app) retest() error {
	a.mu.Lock()
	var nodes []*core.Node
	for _, r := range a.results {
		n := r.Node
		nodes = append(nodes, &n)
	}
	a.mu.Unlock()
	if len(nodes) == 0 {
		return fmt.Errorf("no previous results - run a full test first")
	}
	return a.startTest(nodes)
}

func (a *app) cancelTest() {
	a.testMu.Lock()
	c := a.testCancel
	a.testMu.Unlock()
	if c != nil {
		c()
		a.log("cancelling test…")
	}
}

func (a *app) startTest(nodes []*core.Node) error {
	a.testMu.Lock()
	if a.testing {
		a.testMu.Unlock()
		return fmt.Errorf("a test is already running")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.testing, a.testCancel = true, cancel
	a.testMu.Unlock()

	go func() {
		defer func() {
			if r := recover(); r != nil {
				a.log("tester crashed: %v", r)
				a.emit("test:done", map[string]any{"cancelled": true, "error": fmt.Sprint(r)})
			}
			a.testMu.Lock()
			a.testing, a.testCancel = false, nil
			a.testMu.Unlock()
			cancel()
		}()
		t0 := time.Now()
		meter := &core.Meter{}
		var perSub []core.SourceParse
		if nodes == nil {
			links, fetched := a.fetchSubs(ctx)
			meter.AddPayload(fetched)
			var st core.ParseStats
			nodes, st, perSub = core.ParseSources(links)
			unsup := 0
			for _, v := range st.Unsupported {
				unsup += v
			}
			a.emit("progress", core.Progress{Stage: "parse", Done: st.Parsed, Total: st.Lines, Alive: st.Parsed,
				Message: fmt.Sprintf("%d unique · %d duplicates · %d unsupported", st.Parsed, st.Duplicates, unsup)})
			a.log("parsed %d links → %d unique servers (%d duplicates, %d unsupported)", st.Lines, st.Parsed, st.Duplicates, unsup)
		} else {
			a.emit("progress", core.Progress{Stage: "parse", Done: len(nodes), Total: len(nodes), Alive: len(nodes), Message: "re-testing previous results"})
		}
		a.mu.Lock()
		s := a.settings
		a.mu.Unlock()
		a.feat.PrepareNodes(ctx, nodes, s)
		a.emit("test:start", len(nodes))
		tester := &core.Tester{SB: a.testEng, S: s, Meter: meter,
			Emit: func(p core.Progress) { a.emit("progress", p) },
			Log:  func(l string) { a.log("%s", l) },
			OnResult: func(r *core.Result) {
				a.pendMu.Lock()
				a.pending[r.ID] = *r
				a.pendMu.Unlock()
			},
		}
		results, sc := tester.Run(ctx, nodes)
		sort.SliceStable(results, func(i, j int) bool { return results[i].Delay < results[j].Delay })
		cancelled := ctx.Err() != nil
		if len(results) > 0 || !cancelled {
			a.mu.Lock()
			a.results = results
			a.mu.Unlock()
			_ = a.store.Save("results.json", results)
		}
		if !cancelled && perSub != nil {
			stats := core.ComputeSubStats(perSub, sc.AliveIDs, results, time.Now().Unix())
			a.mu.Lock()
			for i := range a.subs {
				if st, ok := stats[a.subs[i].Name]; ok {
					st := st
					a.subs[i].Stats = &st
				}
			}
			a.saveSubs()
			subsNow := append([]core.Subscription{}, a.subs...)
			a.mu.Unlock()
			a.emit("subs", subsNow)
		}
		time.Sleep(300 * time.Millisecond) // let the last result batch flush first
		a.log("test %s in %s: %d input → %d TCP alive → %d working → %d with exit info · %d clean-checked · used ~%s",
			map[bool]string{true: "cancelled", false: "finished"}[cancelled], time.Since(t0).Round(time.Second),
			sc.Input, sc.Stage1Alive, sc.Stage2Work, sc.Stage3Exit, sc.Fraud, core.FmtMB(sc.Bytes))
		a.emit("test:done", map[string]any{"cancelled": cancelled, "results": views(results), "counts": sc,
			"seconds": time.Since(t0).Seconds()})
	}()
	return nil
}

// ---------------- speed ----------------

func (a *app) startSpeed(ids []string) error {
	var rs []*core.Result
	for _, id := range ids {
		if r := a.findResult(id); r != nil {
			rs = append(rs, r)
		}
	}
	if len(rs) == 0 {
		return fmt.Errorf("no servers to test - run a test first")
	}
	a.speedMu.Lock()
	if a.speedCancel != nil {
		a.speedMu.Unlock()
		return fmt.Errorf("a speed test is already running")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.speedCancel = cancel
	a.speedLast = core.SpeedProgress{Running: true, Total: len(rs)}
	a.speedMu.Unlock()
	a.mu.Lock()
	s := a.settings
	a.mu.Unlock()
	go func() {
		m := &core.Meter{}
		var last core.SpeedProgress
		defer func() {
			if r := recover(); r != nil {
				a.log("speed test crashed: %v", r)
			}
			a.speedMu.Lock()
			a.speedCancel = nil
			a.speedLast = core.SpeedProgress{Running: false, Done: last.Done, Total: len(rs), OK: last.OK, Bytes: m.Total()}
			a.speedMu.Unlock()
			cancel()
		}()
		a.emit("speed", core.SpeedProgress{Running: true, Total: len(rs)})
		a.log("speed test: %d server(s), %s sample each (~%s estimated)", len(rs), core.FmtMB(int64(s.SpeedBytes)),
			core.FmtMB(int64(len(rs))*int64(s.SpeedBytes+core.SpeedOverheadEstimate)))
		err := core.SpeedBatch(ctx, a.testEng, rs, s, m, func(r *core.Result, p core.SpeedProgress) {
			last = p
			a.mu.Lock()
			for i, x := range a.results {
				if x.ID == r.ID {
					c := *r
					a.results[i] = &c
				}
			}
			a.mu.Unlock()
			a.pendMu.Lock()
			a.pending[r.ID] = *r
			a.pendMu.Unlock()
			a.speedMu.Lock()
			a.speedLast = p
			a.speedMu.Unlock()
			a.emit("speed", p)
		})
		a.mu.Lock()
		res := a.results
		a.mu.Unlock()
		_ = a.store.Save("results.json", res)
		cancelled := ctx.Err() != nil && err == context.Canceled
		if err != nil && !cancelled {
			a.log("speed test failed: %v", err)
		}
		a.log("speed test %s: %d/%d measured, used ~%s", map[bool]string{true: "cancelled", false: "finished"}[cancelled],
			last.OK, len(rs), core.FmtMB(m.Total()))
		time.Sleep(300 * time.Millisecond)
		a.emit("speed", core.SpeedProgress{Running: false, Done: last.Done, Total: len(rs), OK: last.OK, Bytes: m.Total()})
		if err != nil && !cancelled && last.Done == 0 {
			a.emit("speed:error", err.Error())
		}
	}()
	return nil
}

// ---------------- helpers ----------------

func (a *app) findResult(id string) *core.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, r := range a.results {
		if r.ID == id {
			c := *r
			return &c
		}
	}
	return nil
}

// pickBest: lowest latency among Clean servers, else the best overall.
func (a *app) pickBest() *core.Result {
	a.mu.Lock()
	defer a.mu.Unlock()
	var best, bestClean *core.Result
	for _, r := range a.results {
		if r.Delay <= 0 {
			continue
		}
		if best == nil || r.Delay < best.Delay {
			best = r
		}
		if r.CleanLabel == "Clean" && (bestClean == nil || r.Delay < bestClean.Delay) {
			bestClean = r
		}
	}
	if bestClean != nil {
		return bestClean
	}
	return best
}

func (a *app) export(onlyClean bool) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var lines []string
	for _, r := range a.results {
		if onlyClean && r.CleanLabel != "Clean" {
			continue
		}
		lines = append(lines, r.Link)
	}
	if len(lines) == 0 {
		return "", fmt.Errorf("nothing to export")
	}
	return base64.StdEncoding.EncodeToString([]byte(strings.Join(lines, "\n"))), nil
}
