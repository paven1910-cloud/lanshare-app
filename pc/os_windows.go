//go:build windows

package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

const (
	runRegPath       = `Software\Microsoft\Windows\CurrentVersion\Run`
	createNoWindow   = 0x08000000
	asfwAny          = ^uintptr(0)
	wmDestroy        = 0x0002
	wmCommand        = 0x0111
	wmApp            = 0x8000
	wmTrayCallback   = wmApp + 1
	wmLButtonUp      = 0x0202
	wmLButtonDblClk  = 0x0203
	wmRButtonUp      = 0x0205
	wmContextMenu    = 0x007B
	nimAdd           = 0x00000000
	nimModify        = 0x00000001
	nimDelete        = 0x00000002
	nifMessage       = 0x00000001
	nifIcon          = 0x00000002
	nifTip           = 0x00000004
	nifInfo          = 0x00000010
	niifInfo         = 0x00000001
	mfString         = 0x00000000
	mfSeparator      = 0x00000800
	mfChecked        = 0x00000008
	tpmRightButton   = 0x0002
	tpmBottomAlign   = 0x0020
	tpmReturnCmd     = 0x0100
	swShow           = 5
	swHide           = 0
	idiApplication   = 32512
	imageIcon        = 1
	lrDefaultSize    = 0x00000040
	lrShared         = 0x00008000
)

const (
	cmdOpenWeb     = 1001
	cmdOpenQR      = 1002
	cmdRefreshWiFi = 1003
	cmdOpenFolder  = 1004
	cmdChangeDir   = 1005
	cmdAutostart   = 1006
	cmdFirewall    = 1007
	cmdUpdate      = 1008
	cmdQuit        = 1009
)

var (
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modShell32  = syscall.NewLazyDLL("shell32.dll")
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")

	procAllowSetForegroundWindow = modUser32.NewProc("AllowSetForegroundWindow")
	procRegisterClassExW         = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW          = modUser32.NewProc("CreateWindowExW")
	procDefWindowProcW           = modUser32.NewProc("DefWindowProcW")
	procGetMessageW              = modUser32.NewProc("GetMessageW")
	procTranslateMessage         = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW         = modUser32.NewProc("DispatchMessageW")
	procPostQuitMessage          = modUser32.NewProc("PostQuitMessage")
	procPostMessageW             = modUser32.NewProc("PostMessageW")
	procDestroyWindow            = modUser32.NewProc("DestroyWindow")
	procLoadImageW               = modUser32.NewProc("LoadImageW")
	procLoadIconW                = modUser32.NewProc("LoadIconW")
	procCreatePopupMenu          = modUser32.NewProc("CreatePopupMenu")
	procAppendMenuW              = modUser32.NewProc("AppendMenuW")
	procSetMenuDefaultItem       = modUser32.NewProc("SetMenuDefaultItem")
	procTrackPopupMenu           = modUser32.NewProc("TrackPopupMenu")
	procDestroyMenu              = modUser32.NewProc("DestroyMenu")
	procGetCursorPos             = modUser32.NewProc("GetCursorPos")
	procSetForegroundWindow      = modUser32.NewProc("SetForegroundWindow")

	procShellNotifyIconW = modShell32.NewProc("Shell_NotifyIconW")
	procShellExecuteW    = modShell32.NewProc("ShellExecuteW")
	procGetModuleHandleW = modKernel32.NewProc("GetModuleHandleW")
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type point struct {
	x, y int32
}

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type notifyIconDataW struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         [16]byte
	hBalloonIcon     uintptr
}

func utf16Ptr(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func copyUTF16(dst []uint16, s string) {
	encoded := utf16.Encode([]rune(s))
	max := len(dst) - 1
	if len(encoded) > max {
		encoded = encoded[:max]
	}
	copy(dst, encoded)
	dst[len(encoded)] = 0
}

func isWindowsOS() bool { return true }

// openURL opens a URL in the default Windows browser.
func openURL(url string) {
	_, _, _ = procAllowSetForegroundWindow.Call(asfwAny)
	_, _, _ = procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(utf16Ptr("open"))),
		uintptr(unsafe.Pointer(utf16Ptr(url))),
		0,
		0,
		swShow,
	)
}

// openFolderInOS brings Windows Explorer to the foreground and highlights selectFile if present.
func openFolderInOS(dirPath, selectFile string) error {
	_, _, _ = procAllowSetForegroundWindow.Call(asfwAny)

	var cmdLine string
	if selectFile != "" {
		if st, err := os.Stat(selectFile); err == nil && !st.IsDir() {
			absFile, err := filepath.Abs(selectFile)
			if err != nil {
				absFile = selectFile
			}
			// Crucial: Windows Explorer requires /select,"<path>" (NO quote before /select!)
			cmdLine = fmt.Sprintf(`explorer.exe /select,"%s"`, filepath.Clean(absFile))
		}
	}
	if cmdLine == "" {
		absDir, err := filepath.Abs(dirPath)
		if err != nil {
			absDir = dirPath
		}
		_ = os.MkdirAll(absDir, 0o755)
		cmdLine = fmt.Sprintf(`explorer.exe "%s"`, filepath.Clean(absDir))
	}

	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: cmdLine}
	return cmd.Start()
}

// pickFolderNative opens the modern Windows folder dialog without flashing a console window.
func pickFolderNative(initialDir string) (string, error) {
	escaped := strings.ReplaceAll(initialDir, "'", "''")
	psScript := fmt.Sprintf(`
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
Add-Type -AssemblyName System.Windows.Forms
$owner = New-Object System.Windows.Forms.Form
$owner.TopMost = $true
$owner.StartPosition = 'CenterScreen'
$owner.ShowInTaskbar = $false
$owner.Opacity = 0
$owner.Width = 1
$owner.Height = 1
$dlg = New-Object System.Windows.Forms.FolderBrowserDialog
$dlg.Description = 'Chọn thư mục lưu file — LanShare'
$dlg.UseDescriptionForTitle = $true
$dlg.ShowNewFolderButton = $true
if (Test-Path -LiteralPath '%s') { $dlg.SelectedPath = '%s' }
$res = $dlg.ShowDialog($owner)
$owner.Dispose()
if ($res -eq [System.Windows.Forms.DialogResult]::OK) {
  [Console]::Out.Write($dlg.SelectedPath)
}
`, escaped, escaped)

	// Encode script as UTF-16LE base64 so Vietnamese chars never get mangled
	utf16Units := utf16.Encode([]rune(psScript))
	rawBytes := make([]byte, len(utf16Units)*2)
	for i, u := range utf16Units {
		rawBytes[2*i] = byte(u)
		rawBytes[2*i+1] = byte(u >> 8)
	}
	encoded := base64.StdEncoding.EncodeToString(rawBytes)

	cmd := exec.Command("powershell.exe", "-NoProfile", "-STA", "-WindowStyle", "Hidden", "-EncodedCommand", encoded)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

func isAutostartSupported() bool { return true }

func isAutostartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runRegPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	val, _, err := k.GetStringValue(AppName)
	return err == nil && strings.TrimSpace(val) != ""
}

func setAutostartEnabled(enabled bool) (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runRegPath, registry.SET_VALUE)
	if err != nil {
		return false, err
	}
	defer k.Close()
	if enabled {
		exe, err := os.Executable()
		if err != nil {
			return false, err
		}
		abs, _ := filepath.Abs(exe)
		cmd := fmt.Sprintf(`"%s" --silent`, abs)
		if err := k.SetStringValue(AppName, cmd); err != nil {
			return false, err
		}
		return true, nil
	}
	_ = k.DeleteValue(AppName)
	return false, nil
}

// setupWindowsFirewall elevates via UAC once to set current Wi-Fi to Private and allow LanShare ports.
func setupWindowsFirewall(port int) error {
	ps := fmt.Sprintf(
		`Get-NetConnectionProfile | Where-Object { $_.NetworkCategory -eq 'Public' } | ForEach-Object { Set-NetConnectionProfile -InterfaceIndex $_.InterfaceIndex -NetworkCategory Private }; `+
			`netsh advfirewall firewall delete rule name="LanShare Wi-Fi Transfer (TCP %d)" | Out-Null; `+
			`netsh advfirewall firewall add rule name="LanShare Wi-Fi Transfer (TCP %d)" dir=in action=allow protocol=TCP localport=%d profile=private,domain | Out-Null; `+
			`netsh advfirewall firewall delete rule name="LanShare Auto-Discovery (UDP %d)" | Out-Null; `+
			`netsh advfirewall firewall add rule name="LanShare Auto-Discovery (UDP %d)" dir=in action=allow protocol=UDP localport=%d profile=private,domain | Out-Null; `+
			`netsh advfirewall firewall delete rule name="LanShare mDNS (UDP 5353)" | Out-Null; `+
			`netsh advfirewall firewall add rule name="LanShare mDNS (UDP 5353)" dir=in action=allow protocol=UDP localport=5353 profile=private,domain | Out-Null`,
		port, port, port, DiscoveryUDPPort, DiscoveryUDPPort, DiscoveryUDPPort,
	)
	utf16Units := utf16.Encode([]rune(ps))
	rawBytes := make([]byte, len(utf16Units)*2)
	for i, u := range utf16Units {
		rawBytes[2*i] = byte(u)
		rawBytes[2*i+1] = byte(u >> 8)
	}
	args := "-NoProfile -WindowStyle Hidden -EncodedCommand " + base64.StdEncoding.EncodeToString(rawBytes)
	ret, _, _ := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(utf16Ptr("runas"))),
		uintptr(unsafe.Pointer(utf16Ptr("powershell.exe"))),
		uintptr(unsafe.Pointer(utf16Ptr(args))),
		0,
		swHide,
	)
	if ret <= 32 {
		return fmt.Errorf("Người dùng đã hủy hoặc không cấp quyền Administrator (mã %d)", ret)
	}
	return nil
}

func listRootEntries() []FolderEntry {
	var drives []FolderEntry
	for ch := 'A'; ch <= 'Z'; ch++ {
		drive := fmt.Sprintf(`%c:\`, ch)
		if _, err := os.Stat(drive); err == nil {
			drives = append(drives, FolderEntry{
				Name: fmt.Sprintf("Ổ đĩa (%c:)", ch),
				Path: drive,
			})
		}
	}
	return drives
}

// ---- Pure-Go Win32 System Tray ----

type trayState struct {
	mu          sync.Mutex
	hwnd        uintptr
	hIcon       uintptr
	port        int
	cfg         *ConfigManager
	disc        *DiscoveryService
	onQuit      func()
	onDirChange func()
}

var globalTray *trayState

func (t *trayState) tipText() string {
	ip := getPrimaryLANIP()
	return fmt.Sprintf("%s v%s — http://%s:%d", AppName, AppVersion, ip, t.port)
}

func (t *trayState) updateTooltip(balloonTitle, balloonBody string) {
	t.mu.Lock()
	hwnd := t.hwnd
	hIcon := t.hIcon
	t.mu.Unlock()
	if hwnd == 0 {
		return
	}
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = hwnd
	nid.uID = 1
	nid.hIcon = hIcon
	nid.uFlags = nifTip
	copyUTF16(nid.szTip[:], t.tipText())
	if balloonBody != "" {
		nid.uFlags |= nifInfo
		nid.dwInfoFlags = niifInfo
		copyUTF16(nid.szInfoTitle[:], balloonTitle)
		copyUTF16(nid.szInfo[:], balloonBody)
	}
	_, _, _ = procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func (t *trayState) showContextMenu() {
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	addItem := func(id uintptr, label string, flags uintptr) {
		_, _, _ = procAppendMenuW.Call(hMenu, flags, id, uintptr(unsafe.Pointer(utf16Ptr(label))))
	}
	addSep := func() {
		_, _, _ = procAppendMenuW.Call(hMenu, mfSeparator, 0, 0)
	}

	addItem(cmdOpenWeb, "Mở giao diện Web", mfString)
	addItem(cmdOpenQR, "Hiện mã QR kết nối Samsung S25", mfString)
	addItem(cmdRefreshWiFi, "Làm mới kết nối Wi-Fi (cập nhật IP mới)", mfString)
	addSep()
	addItem(cmdOpenFolder, "Mở thư mục lưu file", mfString)
	addItem(cmdChangeDir, "Đổi thư mục lưu...", mfString)
	addSep()
	autoFlags := uintptr(mfString)
	if isAutostartEnabled() {
		autoFlags |= mfChecked
	}
	addItem(cmdAutostart, "Khởi động cùng Windows", autoFlags)
	addItem(cmdFirewall, "Mở Windows Firewall & đặt Wi-Fi Private", mfString)
	addItem(cmdUpdate, fmt.Sprintf("Kiểm tra cập nhật (v%s)", AppVersion), mfString)
	addSep()
	addItem(cmdQuit, "Thoát LanShare", mfString)

	_, _, _ = procSetMenuDefaultItem.Call(hMenu, cmdOpenWeb, 0)

	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForegroundWindow.Call(t.hwnd)

	chosen, _, _ := procTrackPopupMenu.Call(
		hMenu,
		tpmRightButton|tpmBottomAlign|tpmReturnCmd,
		uintptr(pt.x),
		uintptr(pt.y),
		0,
		t.hwnd,
		0,
	)
	if chosen != 0 {
		t.handleCommand(chosen)
	}
}

func (t *trayState) handleCommand(cmd uintptr) {
	localURL := fmt.Sprintf("http://localhost:%d", t.port)
	switch cmd {
	case cmdOpenWeb:
		openURL(localURL)
	case cmdOpenQR:
		openURL(localURL + "/?qr=1")
	case cmdRefreshWiFi:
		go func() {
			t.disc.RefreshIfNeeded(true)
			ip := getPrimaryLANIP()
			t.updateTooltip("LanShare — Đã cập nhật Wi-Fi", fmt.Sprintf("Địa chỉ mới: http://%s:%d", ip, t.port))
		}()
	case cmdOpenFolder:
		go func() {
			_ = openFolderInOS(t.cfg.SaveDir(), "")
		}()
	case cmdChangeDir:
		go func() {
			selected, err := pickFolderNative(t.cfg.SaveDir())
			if err == nil && selected != "" {
				if resolved, err := t.cfg.UpdateSaveDir(selected, true); err == nil {
					if t.onDirChange != nil {
						t.onDirChange()
					}
					t.updateTooltip("LanShare", "Đã đổi thư mục lưu sang: "+resolved)
				}
			}
		}()
	case cmdAutostart:
		_, _ = setAutostartEnabled(!isAutostartEnabled())
	case cmdFirewall:
		go func() {
			if err := setupWindowsFirewall(t.port); err == nil {
				t.updateTooltip("LanShare — Firewall", "Đã mở cổng Wi-Fi Private & tự tìm kiếm cho Samsung S25!")
			}
		}()
	case cmdUpdate:
		openURL(localURL + "/?update=1")
	case cmdQuit:
		_, _, _ = procDestroyWindow.Call(t.hwnd)
	}
}

func trayWndProc(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
	switch message {
	case wmTrayCallback:
		switch lParam & 0xFFFF {
		case wmLButtonUp, wmLButtonDblClk:
			if globalTray != nil {
				globalTray.handleCommand(cmdOpenWeb)
			}
		case wmRButtonUp, wmContextMenu:
			if globalTray != nil {
				globalTray.showContextMenu()
			}
		}
		return 0
	case wmCommand:
		if globalTray != nil {
			globalTray.handleCommand(wParam & 0xFFFF)
		}
		return 0
	case wmDestroy:
		if globalTray != nil {
			var nid notifyIconDataW
			nid.cbSize = uint32(unsafe.Sizeof(nid))
			nid.hWnd = hwnd
			nid.uID = 1
			_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
			if globalTray.onQuit != nil {
				globalTray.onQuit()
			}
		}
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(message), wParam, lParam)
	return ret
}

func runSystemTray(cfg *ConfigManager, disc *DiscoveryService, port int, showUpdatedBalloon bool, onQuit func(), onDirChange func()) (stopTray func(), ran bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hInstance, _, _ := procGetModuleHandleW.Call(0)
	className := utf16Ptr("LanShareTrayWindowClass")

	hIcon, _, _ := procLoadImageW.Call(hInstance, 1, imageIcon, 0, 0, lrDefaultSize|lrShared)
	if hIcon == 0 {
		hIcon, _, _ = procLoadIconW.Call(0, idiApplication)
	}

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   syscall.NewCallback(trayWndProc),
		hInstance:     hInstance,
		hIcon:         hIcon,
		hIconSm:       hIcon,
		lpszClassName: className,
	}
	_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(utf16Ptr(AppName))),
		0, 0, 0, 0, 0,
		0, 0, hInstance, 0,
	)
	if hwnd == 0 {
		return nil, false
	}

	globalTray = &trayState{
		hwnd:        hwnd,
		hIcon:       hIcon,
		port:        port,
		cfg:         cfg,
		disc:        disc,
		onQuit:      onQuit,
		onDirChange: onDirChange,
	}

	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = hwnd
	nid.uID = 1
	nid.uFlags = nifMessage | nifIcon | nifTip
	nid.uCallbackMessage = wmTrayCallback
	nid.hIcon = hIcon
	copyUTF16(nid.szTip[:], globalTray.tipText())
	if showUpdatedBalloon {
		nid.uFlags |= nifInfo
		nid.dwInfoFlags = niifInfo
		copyUTF16(nid.szInfoTitle[:], "LanShare đã cập nhật xong!")
		copyUTF16(nid.szInfo[:], fmt.Sprintf("Đang chạy phiên bản mới v%s", AppVersion))
	}
	_, _, _ = procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))

	stopFn := func() {
		_, _, _ = procPostMessageW.Call(hwnd, wmDestroy, 0, 0)
	}

	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	return stopFn, true
}

func notifyTrayIPChanged(newIP string) {
	if globalTray != nil {
		globalTray.updateTooltip("", "")
	}
}
