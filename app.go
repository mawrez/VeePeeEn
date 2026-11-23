package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"veepeeen/core"
)

const appVersion = "1.4.2"

// App is bound to the frontend (window.go.main.App.*).
type App struct {
	ctx   context.Context
	store *core.Store
	sb    *core.SingBox
	conn  *core.Connector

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

	upd updater

	ov *ovpnMgr // OpenVPN section (app_ovpn.go)

	feat *core.Features // WARP account + clean Cloudflare IPs (1.4.0)
}

// NewApp creates the app.
func NewApp() *App { return &App{pending: map[string]core.Result{}} }

func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(exe)
}

func singBoxPath() string {
	name := "sing-box"
	if runtime.GOOS == "windows" {
		name = "sing-box.exe"
	}
	for _, p := range []string{filepath.Join(exeDir(), name), filepath.Join(exeDir(), "bin", name), name} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return filepath.Join(exeDir(), name)
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	st, err := core.NewStore()
	if err != nil {
		a.log("cannot create data dir: %v", err)
		st = &core.Store{Dir: os.TempDir()}
	}
	a.store = st
	core.SetPIDFile(st.Path("sidecars.json"))
	if n := core.KillOrphans(); n > 0 {
		a.log("cleaned up %d orphaned sing-box process(es) from a previous session", n)
	}
	a.sb = &core.SingBox{Bin: singBoxPath(), WorkDir: st.Path("work")}
	a.conn = &core.Connector{SB: a.sb, Store: st, SelfNames: []string{"VeePeeEn.exe", "sing-box.exe"},
		OnState: func(s core.ConnState) { a.emit("conn", s) },
		OnLog:   func(l string) { a.log("%s", l) },
	}
	a.feat = &core.Features{Store: st, Log: func(l string) { a.log("%s", l) }, Emit: a.emit, ProxyURL: a.conn.ProxyURL}
	if dir, err := core.EnsureRuleSets(st.Path("rules")); err == nil {
		a.conn.RuleDir = dir
	} else {
		a.log("Iran rule sets unavailable: %v", err)
	}
	a.conn.Warp = a.feat.Warp
	a.conn.Candidates = func() []*core.Result {
		a.mu.Lock()
		defer a.mu.Unlock()
		return append([]*core.Result{}, a.results...)
	}
	if msg := a.conn.RecoverAfterCrash(); msg != "" {
		a.log("%s", msg)
	}

	a.settings = core.DefaultSettings()
	a.settings.Ver = 0 // a file without "ver" was written by 1.0.x
	if a.store.Load("settings.json", &a.settings) {
		a.settings.Migrate()
	}
	a.settings.Normalize()
	_ = a.store.Save("settings.json", a.settings)
	if !a.store.Load("subscriptions.json", &a.subs) || len(a.subs) == 0 {
		a.subs = core.DefaultSubscriptions()
		_ = a.store.Save("subscriptions.json", a.subs)
	}
	a.store.Load("results.json", &a.results)
	for _, r := range a.results {
		r.Name = core.StripLeadingFlags(r.Name) // results saved by 1.1.0 kept the publisher's flag
	}
	a.log("VeePeeEn %s · %s · data in %s · admin=%v", appVersion, a.sb.Version(), st.Dir, core.IsElevated())

	a.ovpnInit()

	go a.flushLoop()
	go a.updateLoop()
}

func (a *App) shutdown(ctx context.Context) {
	a.CancelTest()
	if a.ov != nil {
		a.CancelOvpnTest()
		a.ov.runner.Disconnect()
	}
	if a.conn != nil {
		a.conn.Disconnect()
	}
}

func (a *App) emit(name string, data any) {
	if a.ctx != nil {
		wruntime.EventsEmit(a.ctx, name, data)
	}
}

func (a *App) log(f string, args ...any) {
	line := time.Now().Format("15:04:05") + "  " + fmt.Sprintf(f, args...)
	a.logMu.Lock()
	a.logs = append(a.logs, line)
	if len(a.logs) > 3000 {
		a.logs = a.logs[len(a.logs)-3000:]
	}
	a.logMu.Unlock()
	a.emit("log", line)
}

// flushLoop batches result updates to the UI every 150ms so 2000 servers never freeze it.
func (a *App) flushLoop() {
	t := time.NewTicker(150 * time.Millisecond)
	for range t.C {
		a.pendMu.Lock()
		if len(a.pending) == 0 {
			a.pendMu.Unlock()
			continue
		}
		batch := make([]core.Result, 0, len(a.pending))
		for _, r := range a.pending {
			batch = append(batch, r)
		}
		a.pending = map[string]core.Result{}
		a.pendMu.Unlock()
		a.emit("results", batch)
	}
}

// ---------------- state ----------------

// State is everything the UI needs on load.
type State struct {
	Version  string                 `json:"version"`
	SingBox  string                 `json:"singbox"`
	DataDir  string                 `json:"dataDir"`
	Admin    bool                   `json:"admin"`
	Settings core.Settings          `json:"settings"`
	Subs     []core.Subscription    `json:"subs"`
	Results  []*core.Result         `json:"results"`
	Conn     core.ConnState         `json:"conn"`
	Testing  bool                   `json:"testing"`
	Logs     []string               `json:"logs"`
	TestURLs []string               `json:"testUrls"`
	Update   UpdateState            `json:"update"`
	Warp     core.WarpInfo          `json:"warp"`
	CleanIPs core.CleanIPState      `json:"cleanIps"`
	Scan     core.CleanScanProgress `json:"cleanScan"`
}

// GetState returns the full UI state.
func (a *App) GetState() State {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.logMu.Lock()
	logs := append([]string{}, a.logs...)
	a.logMu.Unlock()
	a.testMu.Lock()
	testing := a.testing
	a.testMu.Unlock()
	return State{Version: appVersion, SingBox: a.sb.Version(), DataDir: a.store.Dir, Admin: core.IsElevated(),
		Settings: a.settings, Subs: a.subs, Results: a.results, Conn: a.conn.State(), Testing: testing, Logs: logs, TestURLs: core.TestURLChoices, Update: a.updState(),
		Warp: a.feat.WarpInfo(), CleanIPs: a.feat.CleanState(), Scan: a.feat.ScanProgress()}
}

// SaveSettings persists settings.
func (a *App) SaveSettings(s core.Settings) core.Settings {
	s.Normalize()
	a.mu.Lock()
	a.settings = s
	a.mu.Unlock()
	_ = a.store.Save("settings.json", s)
	return s
}

// ResetSettings restores defaults.
func (a *App) ResetSettings() core.Settings { return a.SaveSettings(core.DefaultSettings()) }

// ---------------- subscriptions ----------------

func (a *App) saveSubs() { _ = a.store.Save("subscriptions.json", a.subs) }

// AddSubscription adds a URL.
func (a *App) AddSubscription(url, name string) ([]core.Subscription, error) {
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
	if name == "" {
		name = shortName(url)
	}
	a.subs = append(a.subs, core.Subscription{URL: url, Name: name, Enabled: true})
	a.saveSubs()
	return a.subs, nil
}

func shortName(u string) string {
	p := strings.Split(strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://"), "/")
	if len(p) >= 3 && strings.Contains(p[0], "githubusercontent") {
		return p[1] + "/" + p[2]
	}
	return p[0]
}

// RemoveSubscription removes a URL.
func (a *App) RemoveSubscription(url string) []core.Subscription {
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

// SetSubscriptionEnabled toggles a URL.
func (a *App) SetSubscriptionEnabled(url string, enabled bool) []core.Subscription {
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

// RestoreDefaultSubscriptions re-adds any missing default subscription.
func (a *App) RestoreDefaultSubscriptions() []core.Subscription {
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

func (a *App) fetchSubs(ctx context.Context) ([]core.SourceLinks, int64) {
	a.mu.Lock()
	subs := append([]core.Subscription{}, a.subs...)
	a.mu.Unlock()
	enabled := 0
	for _, s := range subs {
		if s.Enabled {
			enabled++
		}
	}
	proxy := a.conn.ProxyURL()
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

// FetchSubscriptions refreshes counts without testing.
func (a *App) FetchSubscriptions() []core.Subscription {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_, _ = a.fetchSubs(ctx)
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.subs
}

// ---------------- testing ----------------

// StartTest fetches all enabled subscriptions and runs the full pipeline in the background.
func (a *App) StartTest() error { return a.startTest(nil) }

// RetestResults re-runs the pipeline on the current result list only.
func (a *App) RetestResults() error {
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

func (a *App) startTest(nodes []*core.Node) error {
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
			}
			a.testMu.Lock()
			a.testing, a.testCancel = false, nil
			a.testMu.Unlock()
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
			a.log("parsed %d links → %d unique servers (%d duplicates, %d unsupported: %s)", st.Lines, st.Parsed, st.Duplicates, unsup, topReasons(st.Unsupported))
		} else {
			a.emit("progress", core.Progress{Stage: "parse", Done: len(nodes), Total: len(nodes), Alive: len(nodes), Message: "re-testing previous results"})
		}
		a.mu.Lock()
		s := a.settings
		a.mu.Unlock()
		a.feat.PrepareNodes(ctx, nodes, s)
		a.emit("test:start", len(nodes))
		tester := &core.Tester{SB: a.sb, S: s, Meter: meter,
			Emit: func(p core.Progress) { a.emit("progress", p) },
			Log:  func(l string) { a.log("%s", l) },
			OnResult: func(r *core.Result) {
				a.pendMu.Lock()
				a.pending[r.ID] = *r
				a.pendMu.Unlock()
			},
		}
		results, sc := tester.Run(ctx, nodes)
		sortResults(results)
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
			for _, p := range perSub {
				st := stats[p.Name]
				a.log("source %-40s links %4d · parsed %4d · TCP %4d · working %3d (%.1f%%) · clean %d / medium %d / dirty %d",
					p.Name, st.Links, st.Parsed, st.Alive, st.Working, st.Rate, st.Clean, st.Medium, st.Dirty)
			}
		}
		time.Sleep(200 * time.Millisecond) // let the last batch flush first
		a.log("test %s in %s: %d input → %d TCP alive → %d working → %d with exit info · %d clean-checked · %d unreachable · this run used ~%s (%s payload, %d tunnels)",
			map[bool]string{true: "cancelled", false: "finished"}[cancelled], time.Since(t0).Round(time.Second),
			sc.Input, sc.Stage1Alive, sc.Stage2Work, sc.Stage3Exit, sc.Fraud, sc.Input-sc.Stage1Alive,
			core.FmtMB(sc.Bytes), core.FmtMB(sc.PayloadBytes), sc.Tunnels)
		a.emit("test:done", map[string]any{"cancelled": cancelled, "results": results, "counts": sc, "seconds": time.Since(t0).Seconds()})
		if !cancelled && s.AutoConnect && len(results) > 0 && a.conn.State().State != "connected" && !a.ov.runner.Active() {
			_, _ = a.ConnectBest()
		}
	}()
	return nil
}

func topReasons(m map[string]int) string {
	type kv struct {
		k string
		v int
	}
	var l []kv
	for k, v := range m {
		if strings.HasPrefix(k, "ss-method:") {
			k = "ss-method"
		}
		l = append(l, kv{k, v})
	}
	agg := map[string]int{}
	for _, x := range l {
		agg[x.k] += x.v
	}
	l = l[:0]
	for k, v := range agg {
		l = append(l, kv{k, v})
	}
	sort.Slice(l, func(i, j int) bool { return l[i].v > l[j].v })
	var parts []string
	for i, x := range l {
		if i >= 5 {
			break
		}
		parts = append(parts, fmt.Sprintf("%s %d", x.k, x.v))
	}
	return strings.Join(parts, ", ")
}

func sortResults(rs []*core.Result) {
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].Delay < rs[j].Delay })
}

// CancelTest stops a running test.
func (a *App) CancelTest() {
	a.testMu.Lock()
	c := a.testCancel
	a.testMu.Unlock()
	if c != nil {
		c()
		a.log("cancelling test…")
	}
}

// ClearResults empties the results list.
func (a *App) ClearResults() {
	a.mu.Lock()
	a.results = nil
	a.mu.Unlock()
	_ = a.store.Save("results.json", []*core.Result{})
}

// TestSpeed runs an on-demand speed sample for one server (drawer / row button).
func (a *App) TestSpeed(id string) error { return a.StartSpeedTests([]string{id}) }

// StartSpeedTests samples download speed (SpeedBytes each, 2 at a time) for the given servers in
// the background. Progress arrives as "speed" events, updated rows as "results". Cancellable.
func (a *App) StartSpeedTests(ids []string) error {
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
	a.speedMu.Unlock()
	a.mu.Lock()
	s := a.settings
	a.mu.Unlock()
	go func() {
		defer func() {
			if r := recover(); r != nil {
				a.log("speed test crashed: %v", r)
			}
			a.speedMu.Lock()
			a.speedCancel = nil
			a.speedMu.Unlock()
			cancel()
		}()
		m := &core.Meter{}
		a.emit("speed", core.SpeedProgress{Running: true, Total: len(rs)})
		a.log("speed test: %d server(s), %s sample each (~%s estimated)", len(rs), core.FmtMB(int64(s.SpeedBytes)),
			core.FmtMB(int64(len(rs))*int64(s.SpeedBytes+core.SpeedOverheadEstimate)))
		var last core.SpeedProgress
		err := core.SpeedBatch(ctx, a.sb, rs, s, m, func(r *core.Result, p core.SpeedProgress) {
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
		time.Sleep(200 * time.Millisecond)
		a.emit("speed", core.SpeedProgress{Running: false, Done: last.Done, Total: len(rs), OK: last.OK, Bytes: m.Total()})
		if err != nil && !cancelled && last.Done == 0 {
			a.emit("speed:error", err.Error())
		}
	}()
	return nil
}

// CancelSpeedTests stops running speed tests.
func (a *App) CancelSpeedTests() {
	a.speedMu.Lock()
	c := a.speedCancel
	a.speedMu.Unlock()
	if c != nil {
		c()
	}
}

// SetLayout switches between the compact switcher and the full dashboard (remembered).
func (a *App) SetLayout(layout string) core.Settings {
	a.mu.Lock()
	s := a.settings
	a.mu.Unlock()
	s.Layout = layout
	s = a.SaveSettings(s)
	applyWindowLayout(a.ctx, s.Layout)
	return s
}

func applyWindowLayout(ctx context.Context, layout string) {
	if ctx == nil {
		return
	}
	w, h, mw, mh := layoutSize(layout)
	wruntime.WindowSetMinSize(ctx, mw, mh)
	wruntime.WindowSetSize(ctx, w, h)
	wruntime.WindowCenter(ctx)
}

// layoutSize returns width, height, min width, min height for a layout.
func layoutSize(layout string) (int, int, int, int) {
	if layout == "full" {
		return 1280, 820, 1040, 680
	}
	return 420, 700, 380, 600
}

// ---------------- connection ----------------

func (a *App) findResult(id string) *core.Result {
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

// Connect connects to a result by id (in the background; state arrives via "conn" events).
func (a *App) Connect(id string) error {
	r := a.findResult(id)
	if r == nil {
		return fmt.Errorf("server not found - run a test first")
	}
	a.mu.Lock()
	s := a.settings
	a.mu.Unlock()
	go func() {
		// one connection type at a time: stop OpenVPN before sing-box takes over
		if a.ov != nil && a.ov.runner.Active() {
			a.log("switching to v2ray/xray: stopping the OpenVPN connection")
			a.ov.runner.Disconnect()
		}
		_ = a.conn.Connect(r, s)
	}()
	return nil
}

// PickBest returns the best server: lowest latency among Clean, else best overall.
func (a *App) PickBest() *core.Result {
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

// ConnectBest connects to PickBest().
func (a *App) ConnectBest() (string, error) {
	b := a.PickBest()
	if b == nil {
		return "", fmt.Errorf("no working servers yet - run a test first")
	}
	return b.ID, a.Connect(b.ID)
}

// Disconnect stops the connection.
func (a *App) Disconnect() { a.conn.Disconnect() }

// RetryWarp switches the live connection back to WARP and checks it.
func (a *App) RetryWarp() error {
	a.mu.Lock()
	fb := a.settings.WarpFallback
	a.mu.Unlock()
	return a.conn.RetryWarp(fb)
}

// ---------------- export ----------------

// ExportSubscription returns survivors as a base64 subscription (works in v2rayN / Hiddify / NekoBox…).
func (a *App) ExportSubscription(onlyClean bool) (string, error) {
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

// CopyExport copies the export to the clipboard.
func (a *App) CopyExport(onlyClean bool) (int, error) {
	s, err := a.ExportSubscription(onlyClean)
	if err != nil {
		return 0, err
	}
	if err := wruntime.ClipboardSetText(a.ctx, s); err != nil {
		return 0, err
	}
	dec, _ := base64.StdEncoding.DecodeString(s)
	return strings.Count(string(dec), "\n") + 1, nil
}

// SaveExport asks for a file path and writes the export.
func (a *App) SaveExport(onlyClean bool) (string, error) {
	s, err := a.ExportSubscription(onlyClean)
	if err != nil {
		return "", err
	}
	p, err := wruntime.SaveFileDialog(a.ctx, wruntime.SaveDialogOptions{
		Title: "Save subscription", DefaultFilename: "veepeeen-sub.txt",
		Filters: []wruntime.FileFilter{{DisplayName: "Text (*.txt)", Pattern: "*.txt"}},
	})
	if err != nil || p == "" {
		return "", err
	}
	return p, os.WriteFile(p, []byte(s), 0o644)
}

// CopyText copies arbitrary text (e.g. one server link).
func (a *App) CopyText(s string) error { return wruntime.ClipboardSetText(a.ctx, s) }

// OpenDataDir opens %APPDATA%\VeePeeEn in Explorer.
func (a *App) OpenDataDir() { wruntime.BrowserOpenURL(a.ctx, "file:///"+filepath.ToSlash(a.store.Dir)) }

// ClearLogs clears the log buffer.
func (a *App) ClearLogs() {
	a.logMu.Lock()
	a.logs = nil
	a.logMu.Unlock()
}

// ---------- connectivity features (1.4.0) ----------

// SetupWarp registers a free Cloudflare WARP account (~5 KB).
func (a *App) SetupWarp() (core.WarpInfo, error) { return a.feat.SetupWarp() }

// ImportWarp saves a pasted WireGuard / WARP+ config.
func (a *App) ImportWarp(text string) (core.WarpInfo, error) { return a.feat.ImportWarp(text) }

// ResetWarp forgets the WARP account.
func (a *App) ResetWarp() core.WarpInfo { return a.feat.ResetWarp() }

// StartCleanScan probes Cloudflare edge IPs from this network (data estimate shown in the UI first).
func (a *App) StartCleanScan() error {
	a.mu.Lock()
	s := a.settings
	nodes := core.ResultNodes(a.results)
	a.mu.Unlock()
	return a.feat.StartCleanScan(s, nodes, 32)
}

// CancelCleanScan stops a scan.
func (a *App) CancelCleanScan() { a.feat.CancelCleanScan() }

// CleanScanEstimate is the most a scan with the current settings can use, in bytes.
func (a *App) CleanScanEstimate() int64 {
	a.mu.Lock()
	s := a.settings
	a.mu.Unlock()
	return core.ScanEstimate(s.CleanIPSample + len(core.ParseIPList(s.CleanIPList)))
}
