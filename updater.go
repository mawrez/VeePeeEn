package main

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"veepeeen/core"
)

// The read-only update token (fine-grained PAT: Contents read, mawrez/VeePeeEn-releases only) is
// injected at build time from the UPDATE_TOKEN Actions secret, split into two hex halves that are
// XORed together, so it never appears in the repo or as a plain string in the exe:
//
//	-ldflags "-X main.updTokA=<hex(token XOR key)> -X main.updTokB=<hex(key)>"
//
// A build without them (local dev, forks) has the updater disabled.
var updTokA, updTokB string

func updateToken() string {
	a, err1 := hex.DecodeString(updTokA)
	b, err2 := hex.DecodeString(updTokB)
	if err1 != nil || err2 != nil || len(a) == 0 || len(a) != len(b) {
		return ""
	}
	out := make([]byte, len(a))
	for i := range a {
		out[i] = a[i] ^ b[i]
	}
	return strings.TrimSpace(string(out))
}

const (
	updateFirstDelay = 25 * time.Second
	updateInterval   = 15 * time.Minute
)

// UpdateState is pushed to the UI as "update" events.
type UpdateState struct {
	core.UpdateInfo
	Checking    bool   `json:"checking"`
	Downloading bool   `json:"downloading"`
	Installing  bool   `json:"installing"`
	Done        int64  `json:"done"`
	Total       int64  `json:"total"`
	Source      string `json:"source"`
	DlError     string `json:"dlError,omitempty"`
}

type updater struct {
	mu     sync.Mutex
	st     UpdateState
	cancel context.CancelFunc
	token  string
}

func updateDir() string { return filepath.Join(os.TempDir(), "VeePeeEn-update") }

func (a *App) updState() UpdateState {
	a.upd.mu.Lock()
	defer a.upd.mu.Unlock()
	return a.upd.st
}

func (a *App) updPush(f func(*UpdateState)) {
	a.upd.mu.Lock()
	f(&a.upd.st)
	st := a.upd.st
	a.upd.mu.Unlock()
	a.emit("update", st)
}

// updateLoop checks shortly after startup and then every 15 min (if auto-check is on). Never downloads.
func (a *App) updateLoop() {
	a.upd.token = updateToken()
	a.updPush(func(s *UpdateState) { s.Current, s.Enabled = appVersion, a.upd.token != "" })
	go cleanupUpdateDir()
	if a.upd.token == "" {
		a.log("updates: disabled in this build (no update token)")
		return
	}
	time.Sleep(updateFirstDelay)
	for {
		a.mu.Lock()
		auto := a.settings.AutoUpdateCheck
		a.mu.Unlock()
		if auto {
			_ = a.CheckForUpdates()
		}
		time.Sleep(updateInterval)
	}
}

// cleanupUpdateDir removes installers left over from earlier updates.
func cleanupUpdateDir() {
	time.Sleep(10 * time.Second)
	ents, err := os.ReadDir(updateDir())
	if err != nil {
		return
	}
	for _, e := range ents {
		name := e.Name()
		v := strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(name, "VeePeeEn-"), ".part"), "-setup.exe")
		if core.CompareSemver(v, appVersion) <= 0 {
			_ = os.Remove(filepath.Join(updateDir(), name))
		}
	}
}

// GetUpdateState returns the last known update state.
func (a *App) GetUpdateState() UpdateState { return a.updState() }

// CheckForUpdates asks the releases repo now (a few KB, through the VPN proxy when connected).
func (a *App) CheckForUpdates() UpdateState {
	if a.upd.token == "" {
		a.updPush(func(s *UpdateState) { s.Current, s.Enabled = appVersion, false })
		return a.updState()
	}
	st := a.updState()
	if st.Checking || st.Downloading || st.Installing {
		return st
	}
	a.updPush(func(s *UpdateState) { s.Checking = true })
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	info, err := core.CheckUpdate(ctx, appVersion, a.upd.token, a.conn.ProxyURL())
	if err != nil {
		a.log("update check failed (%s): %v", info.Via, err)
	} else if info.Available {
		a.log("update available: %s → %s (%s, via %s)", appVersion, info.Version, core.FmtMB(info.Size), info.Via)
	} else {
		a.log("update check: %s is the latest (via %s)", appVersion, info.Via)
	}
	a.updPush(func(s *UpdateState) {
		if err != nil && s.Available {
			// a failed re-check keeps the update we already know about
			s.Checking, s.Error, s.CheckedAt = false, info.Error, info.CheckedAt
			return
		}
		prevErr := s.DlError
		keep := s.Version == info.Version
		s.UpdateInfo = info
		s.Checking = false
		if !keep {
			s.Done, s.Total, s.DlError = 0, 0, ""
		} else {
			s.DlError = prevErr
		}
	})
	return a.updState()
}

// StartUpdate downloads the installer (through the VPN proxy when connected, cancellable),
// verifies its SHA-256, disconnects, starts the installer silently and quits. Progress arrives as
// "update" events. Only ever runs after the user confirms in the UI.
func (a *App) StartUpdate() error {
	st := a.updState()
	switch {
	case !st.Enabled:
		return core.ErrUpdaterDisabled
	case !st.Available:
		return errors.New("no update available - check again")
	case st.Downloading || st.Installing:
		return errors.New("the update is already downloading")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.upd.mu.Lock()
	a.upd.cancel = cancel
	a.upd.mu.Unlock()
	a.updPush(func(s *UpdateState) { s.Downloading, s.DlError, s.Done, s.Total = true, "", 0, s.Size })
	info := st.UpdateInfo
	go func() {
		defer cancel()
		proxy := a.conn.ProxyURL()
		a.log("update: downloading %s (%s) via %s", info.AssetName, core.FmtMB(info.Size), map[bool]string{true: "VPN proxy", false: "direct"}[proxy != ""])
		path, err := core.DownloadUpdate(ctx, info, a.upd.token, updateDir(), proxy, func(p core.DownloadProgress) {
			a.updPush(func(s *UpdateState) { s.Done, s.Total, s.Source = p.Done, p.Total, p.Source })
		})
		a.upd.mu.Lock()
		a.upd.cancel = nil
		a.upd.mu.Unlock()
		if err != nil {
			msg := err.Error()
			if errors.Is(err, context.Canceled) {
				msg = "cancelled"
				a.log("update: download cancelled (the part already downloaded is kept and resumes next time)")
			} else {
				a.log("update: %s", msg)
			}
			a.updPush(func(s *UpdateState) { s.Downloading, s.DlError = false, msg })
			return
		}
		a.log("update: %s verified (SHA-256 ok), installing…", filepath.Base(path))
		a.updPush(func(s *UpdateState) { s.Downloading, s.Installing = false, true })
		a.installAndQuit(path)
	}()
	return nil
}

// CancelUpdate stops a running download.
func (a *App) CancelUpdate() {
	a.upd.mu.Lock()
	c := a.upd.cancel
	a.upd.mu.Unlock()
	if c != nil {
		c()
	}
}

func (a *App) installAndQuit(path string) {
	// stop everything that holds files in the install dir: tests, speed tests, the tunnel
	a.CancelTest()
	a.CancelSpeedTests()
	a.conn.Disconnect()
	time.Sleep(300 * time.Millisecond)
	if err := launchInstaller(path); err != nil {
		a.log("update: cannot start the installer: %v", err)
		a.updPush(func(s *UpdateState) { s.Installing, s.DlError = false, "cannot start the installer: "+err.Error() })
		return
	}
	// the installer waits for this process to exit, replaces the files and relaunches VeePeeEn
	time.Sleep(500 * time.Millisecond)
	if a.ctx != nil {
		wruntime.Quit(a.ctx)
	}
}
