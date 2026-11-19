//go:build !windows

package core

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

func hideWindow(cmd *exec.Cmd) {}

func attachChild(cmd *exec.Cmd) {}

func killIfSingBox(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/comm")
	if err != nil || !strings.HasPrefix(strings.TrimSpace(string(b)), "sing-box") {
		return false
	}
	return syscall.Kill(pid, syscall.SIGKILL) == nil
}
