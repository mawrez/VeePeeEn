package main

// OpenVPN section: separate server list, sources, prober and connection (openvpn.exe).
// Only one connection type is active at a time: connecting OpenVPN stops sing-box (and restores the
// system proxy), connecting a v2ray/xray server stops OpenVPN.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"veepeeen/core"
	"veepeeen/ovpn"
)

type ovpnMgr struct {
	mu       sync.Mutex
	sources  []ovpn.Source
	profiles []*ovpn.Profile
	vb       *ovpn.VPNBookData
	runner   *ovpn.Runner

	testMu     sync.Mutex
	testing    bool
	testCancel context.CancelFunc

	pendMu  sync.Mutex
	pending map[string]ovpn.Profile
}

const (
	ovpnSourcesFile  = "ovpn_sources.json"
	ovpnProfilesFile = "ovpn_profiles.json"
	ovpnVPNBookFile  = "ovpn_vpnbook.json"
)

func openVPNDir() string {
	for _, p := range []string{filepath.Join(exeDir(), "openvpn"), filepath.Join(exeDir(), "bin", "openvpn")} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return filepath.Join(exeDir(), "openvpn")
}

func (a *App) ovpnInit() {
	m := &ovpnMgr{pending: map[string]ovpn.Profile{}}
	a.ov = m
	var saved []ovpn.Source
	a.store.Load(ovpnSourcesFile, &saved)
	m.sources = ovpn.MergeSources(saved)
	a.store.Load(ovpnProfilesFile, &m.profiles)
	var vb ovpn.VPNBookData
	if a.store.Load(ovpnVPNBookFile, &vb) {
		m.vb = &vb
	}
	m.runner = &ovpn.Runner{BinDir: openVPNDir(), WorkDir: a.store.Path("ovpn"),
		OnState: func(s ovpn.State) { a.emit("ovpn:conn", s) },
		OnLog:   func(l string) { a.log("%s", l) },
	}
	if m.runner.KillOrphan() {
		a.log("cleaned up an orphaned openvpn.exe from a previous session")
	}
	go m.flushLoop(a)
}

func (m *ovpnMgr) flushLoop(a *App) {
	t := time.NewTicker(150 * time.Millisecond)
	for range t.C {
		m.pendMu.Lock()
		if len(m.pending) == 0 {
			m.pendMu.Unlock()
			continue
		}
		batch := make([]ovpn.Profile, 0, len(m.pending))
		for _, p := range m.pending {
			batch = append(batch, p)
		}
		m.pending = map[string]ovpn.Profile{}
		m.pendMu.Unlock()
		a.emit("ovpn:results", batch)
	}
}

func (m *ovpnMgr) enabled(src string) bool {
	for _, s := range m.sources {
		if s.ID == src {
			return s.Enabled
		}
	}
	return false
}

// views returns the visible list (profiles of enabled sources) without configs / passwords.
func (m *ovpnMgr) views() []ovpn.Profile {
	out := make([]ovpn.Profile, 0, len(m.profiles))
	for _, p := range m.profiles {
		if m.enabled(p.Source) {
			out = append(out, p.View())
		}
	}
	return out
}

func (a *App) saveOvpn() {
	_ = a.store.Save(ovpnProfilesFile, a.ov.profiles)
	_ = a.store.Save(ovpnSourcesFile, a.ov.sources)
}

// OvpnUIState is everything the OpenVPN section needs.
type OvpnUIState struct {
	Available bool           `json:"available"`
	Message   string         `json:"message,omitempty"`
	Version   string         `json:"version"`
	Admin     bool           `json:"admin"`
	Sources   []ovpn.Source  `json:"sources"`
	Profiles  []ovpn.Profile `json:"profiles"`
	Conn      ovpn.State     `json:"conn"`
	Testing   bool           `json:"testing"`
	VPNBook   string         `json:"vpnbook,omitempty"` // current shared password age note
}

// GetOvpnState returns the OpenVPN section state.
func (a *App) GetOvpnState() OvpnUIState {
	m := a.ov
	ok, msg := m.runner.Available()
	m.testMu.Lock()
	testing := m.testing
	m.testMu.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	st := OvpnUIState{Available: ok, Message: msg, Version: m.runner.Version(), Admin: core.IsElevated(),
		Sources: append([]ovpn.Source{}, m.sources...), Profiles: m.views(), Conn: m.runner.State(), Testing: testing}
	if st.Conn.State == "" {
		st.Conn.State = "disconnected"
	}
	return st
}

// SetOvpnSourceEnabled toggles a source.
func (a *App) SetOvpnSourceEnabled(id string, on bool) OvpnUIState {
	a.ov.mu.Lock()
	for i := range a.ov.sources {
		if a.ov.sources[i].ID == id {
			a.ov.sources[i].Enabled = on
		}
	}
	a.saveOvpn()
	a.ov.mu.Unlock()
	return a.GetOvpnState()
}

// fetchOvpnSources downloads the enabled built-in lists that are older than maxAge (0 = always).
func (a *App) fetchOvpnSources(ctx context.Context, maxAge time.Duration) int64 {
	m := a.ov
	m.mu.Lock()
	srcs := append([]ovpn.Source{}, m.sources...)
	vbPrev := m.vb
	m.mu.Unlock()
	proxy := a.conn.ProxyURL()
	var wg sync.WaitGroup
	var bmu sync.Mutex
	var nbytes int64
	type res struct {
		id    string
		ps    []ovpn.Profile
		via   string
		err   error
		vb    *ovpn.VPNBookData
		fresh bool
	}
	results := make(chan res, 4)
	total := 0
	for _, s := range srcs {
		if !s.Enabled || s.ID == "imported" {
			continue
		}
		if maxAge > 0 && s.LastFetched > 0 && s.LastError == "" && time.Since(time.Unix(s.LastFetched, 0)) < maxAge {
			a.log("OpenVPN source %s: using the list fetched %s ago", s.Name, time.Since(time.Unix(s.LastFetched, 0)).Round(time.Minute))
			continue
		}
		total++
		wg.Add(1)
		go func(s ovpn.Source) {
			defer wg.Done()
			switch s.ID {
			case "vpngate":
				ps, via, n, err := ovpn.FetchVPNGate(ctx, proxy)
				bmu.Lock()
				nbytes += n
				bmu.Unlock()
				results <- res{id: s.ID, ps: ps, via: via, err: err, fresh: err == nil}
			case "vpnbook":
				d, via, n, err := ovpn.FetchVPNBook(ctx, proxy, vbPrev)
				bmu.Lock()
				nbytes += n
				bmu.Unlock()
				ps := ovpn.VPNBookProfiles(d)
				if err != nil && len(ps) > 0 {
					via = "cached"
				}
				results <- res{id: s.ID, ps: ps, via: via, err: err, vb: d, fresh: err == nil}
			}
		}(s)
	}
	if total == 0 {
		return 0
	}
	a.emit("ovpn:progress", map[string]any{"stage": "fetch", "done": 0, "total": total})
	go func() { wg.Wait(); close(results) }()
	done := 0
	for r := range results {
		done++
		a.emit("ovpn:progress", map[string]any{"stage": "fetch", "done": done, "total": total})
		m.mu.Lock()
		for i := range m.sources {
			if m.sources[i].ID != r.id {
				continue
			}
			src := &m.sources[i]
			src.LastFetched = time.Now().Unix()
			if r.err != nil {
				src.LastError = r.err.Error()
				a.log("OpenVPN source %s failed: %v", src.Name, r.err)
			} else {
				src.LastError = ""
			}
			if len(r.ps) > 0 {
				src.LastCount, src.LastVia = len(r.ps), r.via
				a.log("OpenVPN source %s: %d servers (via %s)", src.Name, len(r.ps), r.via)
			}
			if r.id == "vpnbook" && r.vb != nil {
				src.Note = "shared login: vpnbook / " + r.vb.Password
			}
		}
		if r.vb != nil && r.fresh {
			m.vb = r.vb
			_ = a.store.Save(ovpnVPNBookFile, r.vb)
		}
		if len(r.ps) > 0 {
			m.replaceSource(r.id, r.ps)
		}
		m.mu.Unlock()
	}
	m.mu.Lock()
	a.saveOvpn()
	srcNow := append([]ovpn.Source{}, m.sources...)
	m.mu.Unlock()
	a.emit("ovpn:sources", srcNow)
	return nbytes
}

// replaceSource swaps a source's profiles, keeping test results of servers that are still listed.
func (m *ovpnMgr) replaceSource(src string, ps []ovpn.Profile) {
	old := map[string]*ovpn.Profile{}
	keep := m.profiles[:0]
	for _, p := range m.profiles {
		if p.Source == src {
			old[p.ID] = p
		} else {
			keep = append(keep, p)
		}
	}
	for i := range ps {
		p := ps[i]
		if o, ok := old[p.ID]; ok {
			p.Tested, p.OK, p.RTT, p.TCPMs, p.Err, p.TestedAt = o.Tested, o.OK, o.RTT, o.TCPMs, o.Err, o.TestedAt
		}
		keep = append(keep, &p)
	}
	m.profiles = keep
}

// RefreshOvpnSources downloads the enabled lists now (no probing).
func (a *App) RefreshOvpnSources() OvpnUIState {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	a.fetchOvpnSources(ctx, 0)
	return a.GetOvpnState()
}

// StartOvpnTest refreshes stale lists (or all when force) and probes every server of the enabled sources.
func (a *App) StartOvpnTest(force bool) error { return a.startOvpnTest(true, force) }

// RetestOvpn probes the current list again without downloading anything.
func (a *App) RetestOvpn() error { return a.startOvpnTest(false, false) }

func (a *App) startOvpnTest(fetch, force bool) error {
	m := a.ov
	m.testMu.Lock()
	if m.testing {
		m.testMu.Unlock()
		return fmt.Errorf("an OpenVPN test is already running")
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.testing, m.testCancel = true, cancel
	m.testMu.Unlock()
	a.mu.Lock()
	s := a.settings
	a.mu.Unlock()
	go func() {
		defer func() {
			if r := recover(); r != nil {
				a.log("OpenVPN tester crashed: %v", r)
			}
			m.testMu.Lock()
			m.testing, m.testCancel = false, nil
			m.testMu.Unlock()
			cancel()
		}()
		t0 := time.Now()
		var fetched int64
		if fetch {
			maxAge := time.Duration(s.OvpnMaxAgeMin) * time.Minute
			if force {
				maxAge = 0
			}
			fetched = a.fetchOvpnSources(ctx, maxAge)
		}
		m.mu.Lock()
		var list []*ovpn.Profile
		for _, p := range m.profiles {
			if m.enabled(p.Source) {
				list = append(list, p)
			}
		}
		// probe copies so the UI never sees half-written profiles
		work := make([]*ovpn.Profile, len(list))
		for i, p := range list {
			c := *p
			work[i] = &c
		}
		m.mu.Unlock()
		a.emit("ovpn:start", len(work))
		if ok, _ := m.runner.Available(); m.runner.Active() && ok {
			a.log("OpenVPN test: an OpenVPN connection is up, probes go through it")
		}
		a.log("OpenVPN test: probing %d servers (%d at a time, %d ms timeout, handshake only)", len(work), s.OvpnConcurrency, s.OvpnTimeoutMs)
		res := ovpn.ProbeAll(ctx, work, s.OvpnConcurrency, time.Duration(s.OvpnTimeoutMs)*time.Millisecond,
			func(p *ovpn.Profile) {
				m.pendMu.Lock()
				m.pending[p.ID] = p.View()
				m.pendMu.Unlock()
			},
			func(pp ovpn.ProbeProgress) {
				a.emit("ovpn:progress", map[string]any{"stage": "probe", "done": pp.Done, "total": pp.Total, "ok": pp.OK,
					"bytes": fetched + pp.Bytes, "elapsed": pp.Elapsed})
			})
		cancelled := ctx.Err() != nil
		// write results back + per-source stats
		byID := map[string]*ovpn.Profile{}
		for _, p := range work {
			byID[p.ID] = p
		}
		m.mu.Lock()
		stats := map[string]*ovpn.SourceSet{}
		for _, p := range m.profiles {
			w, ok := byID[p.ID]
			if !ok || !w.Tested {
				continue
			}
			p.Tested, p.OK, p.RTT, p.TCPMs, p.Err, p.TestedAt = w.Tested, w.OK, w.RTT, w.TCPMs, w.Err, w.TestedAt
			st := stats[p.Source]
			if st == nil {
				st = &ovpn.SourceSet{RunAt: time.Now().Unix()}
				stats[p.Source] = st
			}
			st.Servers++
			if p.Proto == "tcp" && p.TCPMs > 0 {
				st.TCPOpen++
			}
			if p.OK {
				st.OK++
				if st.BestRTT == 0 || p.RTT < st.BestRTT {
					st.BestRTT = p.RTT
				}
			}
		}
		if !cancelled {
			for i := range m.sources {
				if st := stats[m.sources[i].ID]; st != nil {
					st.Rate = float64(st.OK) * 100 / float64(max(st.Servers, 1))
					m.sources[i].Stats = st
					a.log("OpenVPN source %-16s servers %3d · TCP open %3d · handshake OK %3d (%.1f%%) · best %d ms",
						m.sources[i].Name, st.Servers, st.TCPOpen, st.OK, st.Rate, st.BestRTT)
				}
			}
		}
		a.saveOvpn()
		views := m.views()
		srcNow := append([]ovpn.Source{}, m.sources...)
		m.mu.Unlock()
		time.Sleep(200 * time.Millisecond)
		a.emit("ovpn:sources", srcNow)
		total := fetched + res.Bytes
		a.log("OpenVPN test %s in %s: %d servers → %d answered the handshake · used ~%s (lists %s, probes %s)",
			map[bool]string{true: "cancelled", false: "finished"}[cancelled], time.Since(t0).Round(time.Second),
			res.Total, res.OK, core.FmtMB(total), core.FmtMB(fetched), fmtKB(res.Bytes))
		a.emit("ovpn:done", map[string]any{"cancelled": cancelled, "profiles": views, "ok": res.OK, "total": res.Total,
			"bytes": total, "seconds": time.Since(t0).Seconds()})
	}()
	return nil
}

func fmtKB(n int64) string { return fmt.Sprintf("%.1f KB", float64(n)/1000) }

// CancelOvpnTest stops a running OpenVPN test.
func (a *App) CancelOvpnTest() {
	a.ov.testMu.Lock()
	c := a.ov.testCancel
	a.ov.testMu.Unlock()
	if c != nil {
		c()
	}
}

func (a *App) findOvpn(id string) *ovpn.Profile {
	a.ov.mu.Lock()
	defer a.ov.mu.Unlock()
	for _, p := range a.ov.profiles {
		if p.ID == id {
			c := *p
			return &c
		}
	}
	return nil
}

// ProbeOvpn re-probes one server (a few hundred bytes); the result arrives as "ovpn:results".
func (a *App) ProbeOvpn(id string) error {
	p := a.findOvpn(id)
	if p == nil {
		return fmt.Errorf("server not found")
	}
	a.mu.Lock()
	s := a.settings
	a.mu.Unlock()
	go func() {
		ovpn.ProbeAll(context.Background(), []*ovpn.Profile{p}, 1, time.Duration(s.OvpnTimeoutMs)*time.Millisecond, nil, nil)
		a.ov.mu.Lock()
		for _, q := range a.ov.profiles {
			if q.ID == p.ID {
				q.Tested, q.OK, q.RTT, q.TCPMs, q.Err, q.TestedAt = p.Tested, p.OK, p.RTT, p.TCPMs, p.Err, p.TestedAt
			}
		}
		a.saveOvpn()
		a.ov.mu.Unlock()
		a.emit("ovpn:results", []ovpn.Profile{p.View()})
	}()
	return nil
}

// ConnectOvpn connects to an OpenVPN profile (in the background; state arrives as "ovpn:conn").
// Any sing-box connection is stopped first (system proxy restored).
func (a *App) ConnectOvpn(id string) error {
	p := a.findOvpn(id)
	if p == nil {
		return fmt.Errorf("server not found - refresh the OpenVPN list")
	}
	if ok, msg := a.ov.runner.Available(); !ok {
		return fmt.Errorf("%s", msg)
	}
	if !core.IsElevated() {
		return fmt.Errorf("OpenVPN needs administrator rights: use \"Restart as administrator\"")
	}
	if p.NeedsAuth && !p.HasCreds {
		return fmt.Errorf("this server needs a username and password: open it and enter them")
	}
	a.mu.Lock()
	s := a.settings
	a.mu.Unlock()
	if st := a.conn.State().State; st == "connected" || st == "connecting" {
		a.log("switching to OpenVPN: stopping the v2ray/xray connection")
	}
	a.conn.Disconnect()
	go func() {
		_ = a.ov.runner.Connect(p, ovpn.Settings{Driver: s.OvpnDriver, TunnelDNS: s.TunnelDNS, RemoteDNS: s.RemoteDNS, LegacyTLS: s.OvpnLegacyTLS})
	}()
	return nil
}

// PickBestOvpn returns the working profile with the lowest handshake RTT.
func (a *App) PickBestOvpn() *ovpn.Profile {
	a.ov.mu.Lock()
	defer a.ov.mu.Unlock()
	var best *ovpn.Profile
	for _, p := range a.ov.profiles {
		if !p.OK || !a.ov.enabled(p.Source) || (p.NeedsAuth && !p.HasCreds) {
			continue
		}
		if best == nil || p.RTT < best.RTT {
			best = p
		}
	}
	if best == nil {
		return nil
	}
	v := best.View()
	return &v
}

// ConnectBestOvpn connects the fastest answering server.
func (a *App) ConnectBestOvpn() (string, error) {
	b := a.PickBestOvpn()
	if b == nil {
		return "", fmt.Errorf("no answering OpenVPN servers yet - run a test first")
	}
	return b.ID, a.ConnectOvpn(b.ID)
}

// DisconnectOvpn stops the OpenVPN connection.
func (a *App) DisconnectOvpn() { a.ov.runner.Disconnect() }

// CheckOvpnExit runs the cleanliness check on the OpenVPN exit IP (on demand, ~10 KB).
func (a *App) CheckOvpnExit() error {
	st := a.ov.runner.State()
	if st.State != "connected" {
		return fmt.Errorf("connect an OpenVPN server first")
	}
	a.mu.Lock()
	s := a.settings
	a.mu.Unlock()
	a.ov.runner.SetExitCheck(nil, true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ip := st.ExitIP
		if ip == "" {
			var err error
			ip, _, err = core.ExitTrace(ctx, "")
			if err != nil {
				a.ov.runner.SetExitCheck(nil, false)
				a.log("OpenVPN exit check failed: %v", err)
				return
			}
		}
		fi := core.ExitFraud(ctx, "", ip, core.FraudKeys{IpapiIs: s.IpapiIsKey, ProxyCheck: s.ProxyCheckKey})
		a.ov.runner.SetExitCheck(fi, false)
		a.log("OpenVPN exit %s: clean score %d (%s, %d sources)", ip, fi.Score, fi.Label, fi.Sources)
	}()
	return nil
}

// ImportOvpnFiles asks for .ovpn files and adds them to the "Imported" source.
func (a *App) ImportOvpnFiles() (int, error) {
	paths, err := wruntime.OpenMultipleFilesDialog(a.ctx, wruntime.OpenDialogOptions{
		Title:   "Import OpenVPN profiles",
		Filters: []wruntime.FileFilter{{DisplayName: "OpenVPN profiles (*.ovpn, *.conf)", Pattern: "*.ovpn;*.conf"}},
	})
	if err != nil || len(paths) == 0 {
		return 0, err
	}
	n := 0
	var errs []string
	for _, p := range paths {
		k, err := a.importOvpnFile(p)
		if err != nil {
			errs = append(errs, filepath.Base(p)+": "+err.Error())
			continue
		}
		n += k
	}
	a.ov.mu.Lock()
	a.saveOvpn()
	a.ov.mu.Unlock()
	if len(errs) > 0 {
		a.log("OpenVPN import: %s", strings.Join(errs, "; "))
		if n == 0 {
			return 0, fmt.Errorf("%s", errs[0])
		}
	}
	a.log("OpenVPN import: %d profile(s) added", n)
	return n, nil
}

func (a *App) importOvpnFile(path string) (int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	if len(b) > 1<<20 {
		return 0, fmt.Errorf("file too large")
	}
	cfg := ovpn.InlineFiles(string(b), filepath.Dir(path))
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	ps, err := ovpn.NewProfiles("imported", name, cfg)
	if err != nil {
		return 0, err
	}
	a.ov.mu.Lock()
	defer a.ov.mu.Unlock()
	have := map[string]int{}
	for i, p := range a.ov.profiles {
		have[p.ID] = i
	}
	for i := range ps {
		p := ps[i]
		p.Fetched = time.Now().Unix()
		if j, ok := have[p.ID]; ok {
			old := a.ov.profiles[j]
			if !p.HasCreds && old.HasCreds {
				p.User, p.Pass, p.HasCreds = old.User, old.Pass, true
			}
			a.ov.profiles[j] = &p
		} else {
			a.ov.profiles = append(a.ov.profiles, &p)
		}
	}
	for i := range a.ov.sources {
		if a.ov.sources[i].ID == "imported" {
			c := 0
			for _, p := range a.ov.profiles {
				if p.Source == "imported" {
					c++
				}
			}
			a.ov.sources[i].LastCount, a.ov.sources[i].LastFetched = c, time.Now().Unix()
		}
	}
	return len(ps), nil
}

// RemoveOvpnProfile deletes an imported profile.
func (a *App) RemoveOvpnProfile(id string) OvpnUIState {
	a.ov.mu.Lock()
	out := a.ov.profiles[:0]
	for _, p := range a.ov.profiles {
		if !(p.ID == id && p.Source == "imported") {
			out = append(out, p)
		}
	}
	a.ov.profiles = out
	a.saveOvpn()
	a.ov.mu.Unlock()
	return a.GetOvpnState()
}

// SetOvpnCredentials stores the username/password of a profile that needs auth-user-pass.
func (a *App) SetOvpnCredentials(id, user, pass string) error {
	user = strings.TrimSpace(user)
	if user == "" || pass == "" {
		return fmt.Errorf("enter both username and password")
	}
	if strings.ContainsAny(user+pass, "\r\n") {
		return fmt.Errorf("username/password can't contain line breaks")
	}
	a.ov.mu.Lock()
	defer a.ov.mu.Unlock()
	for _, p := range a.ov.profiles {
		if p.ID == id {
			p.User, p.Pass, p.HasCreds = user, pass, true
			a.saveOvpn()
			return nil
		}
	}
	return fmt.Errorf("server not found")
}

// SetSection remembers the last chosen section (xray | openvpn).
func (a *App) SetSection(section string) core.Settings {
	a.mu.Lock()
	s := a.settings
	a.mu.Unlock()
	s.Section = section
	return a.SaveSettings(s)
}

// RestartAsAdmin relaunches VeePeeEn elevated and quits this instance.
func (a *App) RestartAsAdmin() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := core.RelaunchElevated(exe, "--elevated --relaunch", filepath.Dir(exe)); err != nil {
		return fmt.Errorf("could not restart as administrator: %v", err)
	}
	a.shutdown(a.ctx)
	wruntime.Quit(a.ctx)
	return nil
}
