package core

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Features holds the 1.4.0 connectivity state shared by the Windows and Android apps:
// the WARP account and the clean Cloudflare IP scan.
type Features struct {
	Store    *Store
	Log      func(string)
	Emit     func(name string, data any) // "cleanscan" (CleanScanProgress), "cleanips" (CleanIPState), "warp" (WarpInfo)
	ProxyURL func() string               // live VeePeeEn proxy ("" when disconnected)

	mu         sync.Mutex
	warp       *WarpAccount
	warpLoaded bool
	clean      CleanIPState
	cleanOK    bool
	scanCancel context.CancelFunc
	scanLast   CleanScanProgress
}

// WarpInfo is what the UI shows about the WARP account (never the private key).
type WarpInfo struct {
	Configured bool   `json:"configured"`
	Source     string `json:"source,omitempty"`
	Address    string `json:"address,omitempty"`
	Endpoint   string `json:"endpoint,omitempty"`
	CreatedAt  int64  `json:"createdAt,omitempty"`
	Busy       bool   `json:"busy,omitempty"`
}

func (f *Features) logf(format string, a ...any) {
	if f.Log != nil {
		f.Log(fmt.Sprintf(format, a...))
	}
}

func (f *Features) emit(name string, data any) {
	if f.Emit != nil {
		f.Emit(name, data)
	}
}

// Warp returns the saved account (nil if none).
func (f *Features) Warp() *WarpAccount {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.warpLoaded {
		var a WarpAccount
		if f.Store.Load(WarpFile, &a) && a.Valid() {
			f.warp = &a
		}
		f.warpLoaded = true
	}
	return f.warp
}

// WarpInfo describes the account for the UI.
func (f *Features) WarpInfo() WarpInfo {
	a := f.Warp()
	if !a.Valid() {
		return WarpInfo{}
	}
	return WarpInfo{Configured: true, Source: a.Source, Address: a.AddrV4, Endpoint: a.Endpoint, CreatedAt: a.CreatedAt}
}

func (f *Features) setWarp(a *WarpAccount) {
	f.mu.Lock()
	f.warp, f.warpLoaded = a, true
	f.mu.Unlock()
	if a == nil {
		_ = f.Store.Save(WarpFile, struct{}{})
	} else {
		_ = f.Store.Save(WarpFile, a)
	}
	f.emit("warp", f.WarpInfo())
}

// SetupWarp registers a free WARP account: directly first, then through the live VeePeeEn
// connection if Cloudflare's API is blocked on this network. ~5 KB.
func (f *Features) SetupWarp() (WarpInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	a, err := RegisterWarp(ctx, "")
	if err != nil {
		f.logf("WARP: direct registration failed (%v)", err)
		if p := f.ProxyURL(); p != "" {
			f.logf("WARP: retrying through the VPN connection")
			a, err = RegisterWarp(ctx, p)
		} else {
			err = fmt.Errorf("Cloudflare's WARP server could not be reached directly (%v). Connect to any server first, then press Set up again: it will register through the VPN", firstLine(err.Error()))
		}
	}
	if err != nil {
		f.logf("WARP: setup failed: %v", err)
		return f.WarpInfo(), err
	}
	f.setWarp(a)
	f.logf("WARP: free account ready (tunnel address %s)", a.AddrV4)
	return f.WarpInfo(), nil
}

// ImportWarp saves a pasted WireGuard / WARP(+) .conf.
func (f *Features) ImportWarp(text string) (WarpInfo, error) {
	a, err := ParseWireGuardConf(text)
	if err != nil {
		return f.WarpInfo(), err
	}
	f.setWarp(a)
	f.logf("WARP: imported WireGuard config (tunnel address %s)", a.AddrV4)
	return f.WarpInfo(), nil
}

// ResetWarp forgets the account.
func (f *Features) ResetWarp() WarpInfo {
	f.setWarp(nil)
	f.logf("WARP: account removed")
	return WarpInfo{}
}

// CleanState returns the last scan.
func (f *Features) CleanState() CleanIPState {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.cleanOK {
		f.Store.Load(CleanIPFile, &f.clean)
		f.cleanOK = true
	}
	return f.clean
}

// ScanProgress returns the running/last scan progress.
func (f *Features) ScanProgress() CleanScanProgress {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.scanLast
	p.Running = f.scanCancel != nil
	return p
}

// ScanEstimate is the most a scan of n IPs can use.
func ScanEstimate(n int) int64 { return int64(n) * CleanProbeBytes }

// StartCleanScan probes s.CleanIPSample edge IPs (+ the user's own list) in the background.
// Data: at most ~7 KB per reachable IP. Runs direct, never through the VPN.
//
// nodes are the user's current configs; their CDN site names are used for the probes.
func (f *Features) StartCleanScan(s Settings, nodes []*Node, concurrency int) error {
	f.mu.Lock()
	if f.scanCancel != nil {
		f.mu.Unlock()
		return fmt.Errorf("a scan is already running")
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.scanCancel = cancel
	f.mu.Unlock()
	extra := ParseIPList(s.CleanIPList)
	n := s.CleanIPSample
	f.logf("Clean IP scan: probing %d Cloudflare edge IPs (+%d of yours), at most ~%s", n, len(extra), FmtMB(ScanEstimate(n+len(extra))))
	go func() {
		defer func() {
			if r := recover(); r != nil {
				f.logf("clean IP scan crashed: %v", r)
			}
			f.mu.Lock()
			f.scanCancel = nil
			f.mu.Unlock()
		}()
		t0 := time.Now()
		hosts := CDNFrontHosts(nodes, 4)
		if len(hosts) > 0 {
			f.logf("Clean IP scan: probe names from your CDN configs: %s", strings.Join(hosts, ", "))
		} else {
			f.logf("Clean IP scan: no Cloudflare CDN configs with TLS found; probing with %s (may be filtered)", DefaultProbeHost)
		}
		var lastP CleanScanProgress
		found := ScanCleanIPs(ctx, n, extra, hosts, concurrency, func(p CleanScanProgress) {
			f.mu.Lock()
			lastP = p
			f.scanLast = p
			f.mu.Unlock()
			f.emit("cleanscan", p)
		})
		cancelled := ctx.Err() != nil
		f.logf("Clean IP scan %s in %s: %d of %d answered%s", map[bool]string{true: "cancelled", false: "finished"}[cancelled],
			time.Since(t0).Round(time.Second), len(found), n+len(extra), bestLine(found))
		f.mu.Lock()
		lp := lastP
		f.mu.Unlock()
		lastP = lp
		f.logf("Clean IP scan: probe name %s; failed at TCP %d, TLS %d, HTTP %d", lastP.Host, lastP.FailTCP, lastP.FailTLS, lastP.FailHTTP)
		if lastP.Error != "" {
			f.logf("Clean IP scan: %s", lastP.Error)
		}
		if len(found) > 0 || !cancelled {
			st := CleanIPState{ScannedAt: time.Now().Unix(), Tested: n + len(extra), IPs: found}
			f.mu.Lock()
			f.clean, f.cleanOK = st, true
			f.mu.Unlock()
			_ = f.Store.Save(CleanIPFile, st)
			f.emit("cleanips", st)
		}
		f.mu.Lock()
		f.scanLast.Running = false
		last := f.scanLast
		f.mu.Unlock()
		f.emit("cleanscan", last)
	}()
	return nil
}

func bestLine(l []CleanIP) string {
	if len(l) == 0 {
		return ""
	}
	return fmt.Sprintf("; best %s (%d ms, %s)", l[0].IP, l[0].Ms, l[0].Colo)
}

// CancelCleanScan stops a running scan.
func (f *Features) CancelCleanScan() {
	f.mu.Lock()
	c := f.scanCancel
	f.mu.Unlock()
	if c != nil {
		c()
	}
}

// ActiveCleanIPs is what tests and connections use: the user's own IPs first, then the best scanned
// ones, s.CleanIPUse in total. Empty when the feature is off or nothing is known yet.
func (f *Features) ActiveCleanIPs(s Settings) []string {
	if !s.CleanIP {
		return nil
	}
	out := ParseIPList(s.CleanIPList)
	seen := map[string]bool{}
	for _, ip := range out {
		seen[ip] = true
	}
	for _, c := range f.CleanState().IPs {
		if len(out) >= s.CleanIPUse {
			break
		}
		if !seen[c.IP] {
			out = append(out, c.IP)
		}
	}
	if len(out) > s.CleanIPUse && len(ParseIPList(s.CleanIPList)) <= s.CleanIPUse {
		out = out[:s.CleanIPUse]
	}
	return out
}

// PrepareNodes applies (or removes) clean IPs on nodes before a test.
func (f *Features) PrepareNodes(ctx context.Context, nodes []*Node, s Settings) {
	ips := f.ActiveCleanIPs(s)
	if s.CleanIP && len(ips) == 0 {
		f.logf("Clean IPs are on but there are none yet: run a scan or add your own in Settings")
	}
	PrepareCleanIPs(ctx, nodes, ips, func(format string, a ...any) { f.logf(format, a...) })
}
