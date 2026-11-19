//go:build windows

package core

import (
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const inetKey = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

// ProxyBackup holds the user's previous WinINet proxy settings.
type ProxyBackup struct {
	Saved    bool   `json:"saved"`
	Enable   uint32 `json:"enable"`
	Server   string `json:"server"`
	Override string `json:"override"`
}

var (
	wininet           = windows.NewLazySystemDLL("wininet.dll")
	internetSetOption = wininet.NewProc("InternetSetOptionW")
)

func refreshInternetSettings() {
	const optSettingsChanged, optRefresh = 39, 37
	internetSetOption.Call(0, optSettingsChanged, 0, 0)
	internetSetOption.Call(0, optRefresh, 0, 0)
}

// ReadSystemProxy snapshots the current settings.
func ReadSystemProxy() (ProxyBackup, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, inetKey, registry.QUERY_VALUE)
	if err != nil {
		return ProxyBackup{}, err
	}
	defer k.Close()
	b := ProxyBackup{Saved: true}
	if v, _, err := k.GetIntegerValue("ProxyEnable"); err == nil {
		b.Enable = uint32(v)
	}
	b.Server, _, _ = k.GetStringValue("ProxyServer")
	b.Override, _, _ = k.GetStringValue("ProxyOverride")
	return b, nil
}

// SetSystemProxy points WinINet (Edge/Chrome/most apps) at 127.0.0.1:port.
func SetSystemProxy(port int) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, inetKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.SetStringValue("ProxyServer", "127.0.0.1:"+itoa(port)); err != nil {
		return err
	}
	_ = k.SetStringValue("ProxyOverride", "localhost;127.*;10.*;172.16.*;172.17.*;172.18.*;172.19.*;172.20.*;172.21.*;172.22.*;172.23.*;172.24.*;172.25.*;172.26.*;172.27.*;172.28.*;172.29.*;172.30.*;172.31.*;192.168.*;<local>")
	if err := k.SetDWordValue("ProxyEnable", 1); err != nil {
		return err
	}
	refreshInternetSettings()
	return nil
}

// RestoreSystemProxy puts back the snapshot (or just disables the proxy if none).
func RestoreSystemProxy(b ProxyBackup) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, inetKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if b.Saved {
		_ = k.SetStringValue("ProxyServer", b.Server)
		_ = k.SetStringValue("ProxyOverride", b.Override)
		_ = k.SetDWordValue("ProxyEnable", b.Enable)
	} else {
		_ = k.SetDWordValue("ProxyEnable", 0)
	}
	refreshInternetSettings()
	return nil
}

// IsElevated reports whether we run as administrator.
func IsElevated() bool { return windows.GetCurrentProcessToken().IsElevated() }

// RelaunchElevated restarts the current exe via ShellExecute "runas".
func RelaunchElevated(exe, args, cwd string) error {
	verb, _ := syscall.UTF16PtrFromString("runas")
	file, _ := syscall.UTF16PtrFromString(exe)
	a, _ := syscall.UTF16PtrFromString(args)
	dir, _ := syscall.UTF16PtrFromString(cwd)
	return windows.ShellExecute(0, verb, file, a, dir, windows.SW_NORMAL)
}
