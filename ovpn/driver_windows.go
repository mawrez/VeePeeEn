//go:build windows

package ovpn

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"veepeeen/core"
)

// Adapter names VeePeeEn creates (once) for openvpn.exe.
const (
	tapAdapterName = "VeePeeEn TAP"
	dcoAdapterName = "VeePeeEn DCO"
)

var adapterMu sync.Mutex

type adapter struct{ GUID, Name string }

func runTool(timeout time.Duration, exe string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	core.PrepareChild(cmd)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func listAdapters(tapctl, hwid string) []adapter {
	out, err := runTool(20*time.Second, tapctl, "list", "--hwid", hwid)
	if err != nil && out == "" {
		return nil
	}
	var l []adapter
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		a := adapter{GUID: strings.TrimSpace(parts[0])}
		if len(parts) == 2 {
			a.Name = strings.TrimSpace(parts[1])
		}
		l = append(l, a)
	}
	return l
}

func windowsBuild() uint32 {
	v := windows.RtlGetVersion()
	return v.BuildNumber
}

// EnsureAdapter makes sure a tap-windows6 / ovpn-dco adapter exists for VeePeeEn and returns its
// name: an existing "VeePeeEn TAP"/"VeePeeEn DCO" adapter is reused; otherwise the bundled, Microsoft
// signed driver package is added to the driver store (pnputil) and the adapter is created with the
// official tapctl.exe. Needs admin (VeePeeEn runs elevated).
func EnsureAdapter(binDir, driver string, logf func(string, ...any)) (string, string, error) {
	adapterMu.Lock()
	defer adapterMu.Unlock()
	tapctl := filepath.Join(binDir, "tapctl.exe")
	if _, err := os.Stat(tapctl); err != nil {
		return "", "", fmt.Errorf("tapctl.exe is missing from %s (reinstall VeePeeEn)", binDir)
	}
	hwid, want, inf := `root\tap0901`, tapAdapterName, filepath.Join(binDir, "drivers", "tap-windows6", "OemVista.inf")
	if driver == "ovpn-dco" {
		sub := "win10"
		if windowsBuild() >= 22000 {
			sub = "win11"
		}
		hwid, want, inf = "ovpn-dco", dcoAdapterName, filepath.Join(binDir, "drivers", "ovpn-dco", sub, "ovpn-dco.inf")
	}
	existing := listAdapters(tapctl, hwid)
	for _, a := range existing {
		if strings.EqualFold(a.Name, want) {
			return a.Name, driver, nil
		}
	}
	if _, err := os.Stat(inf); err != nil {
		return "", "", fmt.Errorf("driver package missing: %s (reinstall VeePeeEn)", inf)
	}
	logf("OpenVPN: installing the %s driver (first use)…", driver)
	pnputil := filepath.Join(os.Getenv("SystemRoot"), "System32", "pnputil.exe")
	if out, err := runTool(90*time.Second, pnputil, "/add-driver", inf, "/install"); err != nil {
		// non-zero also means "already installed / up to date"; tapctl tells the real story
		logf("OpenVPN: pnputil: %v: %s", err, lastLine(out))
	}
	out, err := runTool(90*time.Second, tapctl, "create", "--hwid", hwid, "--name", want)
	if err != nil {
		logf("OpenVPN: tapctl create failed: %v: %s", err, lastLine(out))
		if len(existing) > 0 {
			logf("OpenVPN: using the existing adapter %q", existing[0].Name)
			return existing[0].Name, driver, nil
		}
		return "", "", fmt.Errorf("could not create the %s network adapter (%s). Windows may have blocked the driver; see Logs", driver, lastLine(out))
	}
	guid := ""
	for _, f := range strings.Fields(out) {
		if strings.HasPrefix(f, "{") {
			guid = f
		}
	}
	for _, a := range listAdapters(tapctl, hwid) {
		if (guid != "" && strings.EqualFold(a.GUID, guid)) || strings.EqualFold(a.Name, want) {
			logf("OpenVPN: created adapter %q %s", a.Name, a.GUID)
			return a.Name, driver, nil
		}
	}
	return want, driver, nil
}

func lastLine(s string) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	r := strings.TrimSpace(l[len(l)-1])
	if len(r) > 160 {
		r = r[:160]
	}
	return r
}

func killIfOurOpenVPN(pid int, binDir string) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return false
	}
	img := windows.UTF16ToString(buf[:n])
	if !strings.EqualFold(filepath.Base(img), "openvpn.exe") || !strings.EqualFold(filepath.Dir(img), filepath.Clean(binDir)) {
		return false
	}
	return windows.TerminateProcess(h, 1) == nil
}
