//go:build !windows

package main

import (
	"errors"
	"os/exec"
	"runtime"
)

func isWindowsOS() bool { return false }

func openURL(url string) {
	switch runtime.GOOS {
	case "darwin":
		_ = exec.Command("open", url).Start()
	default:
		_ = exec.Command("xdg-open", url).Start()
	}
}

func openFolderInOS(dirPath, selectFile string) error {
	switch runtime.GOOS {
	case "darwin":
		if selectFile != "" {
			return exec.Command("open", "-R", selectFile).Start()
		}
		return exec.Command("open", dirPath).Start()
	default:
		return exec.Command("xdg-open", dirPath).Start()
	}
}

func pickFolderNative(initialDir string) (string, error) {
	return "", errors.New("Hộp thoại chọn thư mục gốc chỉ hỗ trợ trên Windows.")
}

func isAutostartSupported() bool                 { return false }
func isAutostartEnabled() bool                   { return false }
func setAutostartEnabled(bool) (bool, error)     { return false, errors.New("Chỉ hỗ trợ trên Windows.") }
func setupWindowsFirewall(int) error             { return errors.New("Chỉ hỗ trợ trên Windows.") }
func listRootEntries() []FolderEntry             { return []FolderEntry{{Name: "/", Path: "/"}} }
func notifyTrayIPChanged(string)                 {}

func runSystemTray(*ConfigManager, *DiscoveryService, int, bool, func(), func()) (func(), bool) {
	return nil, false
}
