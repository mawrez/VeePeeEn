//go:build !windows

package ovpn

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

// EnsureAdapter is a no-op outside Windows (openvpn creates its tun device itself).
func EnsureAdapter(binDir, driver string, logf func(string, ...any)) (string, string, error) {
	return "", "", nil
}

func killIfOurOpenVPN(pid int, binDir string) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/comm")
	if err != nil || !strings.HasPrefix(strings.TrimSpace(string(b)), "openvpn") {
		return false
	}
	return syscall.Kill(pid, syscall.SIGTERM) == nil
}
