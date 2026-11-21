//go:build windows

package main

import (
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

// launchInstaller starts the NSIS installer silently (/S). ShellExecute "open" lets an elevated
// VeePeeEn start it elevated without a prompt (it can then close and replace the elevated app);
// the installer relaunches VeePeeEn when it is done.
func launchInstaller(path string) error {
	verb, _ := syscall.UTF16PtrFromString("open")
	file, _ := syscall.UTF16PtrFromString(path)
	args, _ := syscall.UTF16PtrFromString("/S /UPDATE")
	dir, _ := syscall.UTF16PtrFromString(filepath.Dir(path))
	return windows.ShellExecute(0, verb, file, args, dir, windows.SW_HIDE)
}
