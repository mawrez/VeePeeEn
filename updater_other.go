//go:build !windows

package main

import "errors"

// launchInstaller is Windows-only: the desktop app ships as a Windows NSIS installer.
func launchInstaller(path string) error {
	return errors.New("self-update is only supported on Windows")
}
