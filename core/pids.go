package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

// PID tracking so a crashed/killed app can clean up orphaned sing-box sidecars on next start.
var (
	pidMu   sync.Mutex
	pidSet  = map[int]bool{}
	pidFile string
)

// SetPIDFile sets where running sidecar PIDs are persisted.
func SetPIDFile(p string) { pidMu.Lock(); pidFile = p; pidMu.Unlock() }

func savePIDs() {
	if pidFile == "" {
		return
	}
	var l []int
	for p := range pidSet {
		l = append(l, p)
	}
	b, _ := json.Marshal(l)
	_ = os.MkdirAll(filepath.Dir(pidFile), 0o755)
	_ = os.WriteFile(pidFile, b, 0o600)
}

func trackPID(p int)   { pidMu.Lock(); pidSet[p] = true; savePIDs(); pidMu.Unlock() }
func untrackPID(p int) { pidMu.Lock(); delete(pidSet, p); savePIDs(); pidMu.Unlock() }

// KillOrphans kills sidecars left over from a previous crashed run (only processes whose image is sing-box).
func KillOrphans() int {
	pidMu.Lock()
	defer pidMu.Unlock()
	if pidFile == "" {
		return 0
	}
	b, err := os.ReadFile(pidFile)
	if err != nil {
		return 0
	}
	var l []int
	_ = json.Unmarshal(b, &l)
	n := 0
	for _, p := range l {
		if killIfSingBox(p) {
			n++
		}
	}
	_ = os.Remove(pidFile)
	return n
}

func itoa(i int) string { return strconvItoa(i) }

var strconvItoa = strconv.Itoa
