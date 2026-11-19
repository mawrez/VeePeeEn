//go:build !windows

package core

import "errors"

// ProxyBackup holds the user's previous proxy settings (Windows only).
type ProxyBackup struct {
	Saved    bool   `json:"saved"`
	Enable   uint32 `json:"enable"`
	Server   string `json:"server"`
	Override string `json:"override"`
}

func ReadSystemProxy() (ProxyBackup, error)        { return ProxyBackup{}, nil }
func SetSystemProxy(port int) error                { return errors.New("system proxy is only supported on Windows") }
func RestoreSystemProxy(b ProxyBackup) error       { return nil }
func IsElevated() bool                             { return true }
func RelaunchElevated(exe, args, cwd string) error { return errors.New("not supported") }
