package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Injected via -ldflags at build time
var (
	AppVersion = "2.0.0"
	GitHubRepo = "paven1910-cloud/lanshare-app"
)

type ReleaseManifest struct {
	Version            string `json:"version"`
	AndroidVersionCode int    `json:"android_version_code"`
	PublishedAt        string `json:"published_at"`
	Changelog          string `json:"changelog"`
	PCURL              string `json:"pc_url"`
	PCSha256           string `json:"pc_sha256"`
	PCSize             int64  `json:"pc_size"`
	AndroidURL         string `json:"android_url"`
	AndroidSha256      string `json:"android_sha256"`
	AndroidSize        int64  `json:"android_size"`
}

type UpdateCheckResult struct {
	CurrentVersion     string `json:"current_version"`
	LatestVersion      string `json:"latest_version"`
	HasUpdate          bool   `json:"has_update"`
	Changelog          string `json:"changelog"`
	PublishedAt        string `json:"published_at"`
	PCURL              string `json:"pc_url"`
	PCSize             int64  `json:"pc_size"`
	AndroidURL         string `json:"android_url"`
	AndroidVersionCode int    `json:"android_version_code"`
	AndroidSha256      string `json:"android_sha256"`
	AndroidSize        int64  `json:"android_size"`
	CanSelfUpdate      bool   `json:"can_self_update"`
	RepoURL            string `json:"repo_url"`
}

type Updater struct {
	mu          sync.Mutex
	inProgress  bool
	progressPct int
	statusText  string
	lastErr     string
	manifestURL string
}

func NewUpdater() *Updater {
	return &Updater{
		manifestURL: fmt.Sprintf("https://github.com/%s/releases/latest/download/latest.json", GitHubRepo),
	}
}

func CleanupOldBinary() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	oldPath := exe + ".old"
	// Retry briefly in case the exiting previous process is still releasing its handle
	for i := 0; i < 6; i++ {
		if _, err := os.Stat(oldPath); os.IsNotExist(err) {
			return
		}
		if os.Remove(oldPath) == nil {
			return
		}
		time.Sleep(350 * time.Millisecond)
	}
}

func parseSemver(v string) [3]int {
	clean := strings.TrimPrefix(strings.TrimSpace(v), "v")
	if idx := strings.IndexAny(clean, "-+"); idx >= 0 {
		clean = clean[:idx]
	}
	parts := strings.Split(clean, ".")
	var out [3]int
	for i := 0; i < 3 && i < len(parts); i++ {
		n, _ := strconv.Atoi(parts[i])
		out[i] = n
	}
	return out
}

func isNewerVersion(latest, current string) bool {
	a := parseSemver(latest)
	b := parseSemver(current)
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	return false
}

func (u *Updater) FetchManifest() (*ReleaseManifest, error) {
	client := &http.Client{Timeout: 12 * time.Second}
	req, err := http.NewRequest("GET", fmt.Sprintf("%s?t=%d", u.manifestURL, time.Now().Unix()), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "LanShare-PC/"+AppVersion)
	req.Header.Set("Cache-Control", "no-cache")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Không kết nối được tới máy chủ cập nhật: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Máy chủ cập nhật phản hồi lỗi HTTP %d", resp.StatusCode)
	}

	var m ReleaseManifest
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&m); err != nil {
		return nil, fmt.Errorf("Không đọc được thông tin phiên bản mới: %w", err)
	}
	if m.Version == "" {
		return nil, errors.New("Tệp thông tin cập nhật không hợp lệ.")
	}
	return &m, nil
}

func (u *Updater) Check() (*UpdateCheckResult, error) {
	m, err := u.FetchManifest()
	if err != nil {
		return nil, err
	}
	return &UpdateCheckResult{
		CurrentVersion:     AppVersion,
		LatestVersion:      m.Version,
		HasUpdate:          isNewerVersion(m.Version, AppVersion),
		Changelog:          m.Changelog,
		PublishedAt:        m.PublishedAt,
		PCURL:              m.PCURL,
		PCSize:             m.PCSize,
		AndroidURL:         m.AndroidURL,
		AndroidVersionCode: m.AndroidVersionCode,
		AndroidSha256:      m.AndroidSha256,
		AndroidSize:        m.AndroidSize,
		CanSelfUpdate:      runtime.GOOS == "windows",
		RepoURL:            "https://github.com/" + GitHubRepo + "/releases/latest",
	}, nil
}

func (u *Updater) Status() map[strKey]any {
	u.mu.Lock()
	defer u.mu.Unlock()
	return map[strKey]any{
		"in_progress": u.inProgress,
		"progress":    u.progressPct,
		"status":      u.statusText,
		"error":       u.lastErr,
		"version":     AppVersion,
	}
}

type strKey = string

func (u *Updater) ApplySelfUpdate(onBeforeExit func()) (*ReleaseManifest, error) {
	if runtime.GOOS != "windows" {
		return nil, errors.New("Tính năng tự cập nhật .exe chỉ chạy trên Windows.")
	}

	u.mu.Lock()
	if u.inProgress {
		u.mu.Unlock()
		return nil, errors.New("Đang tải bản cập nhật, vui lòng chờ giây lát...")
	}
	u.inProgress = true
	u.progressPct = 5
	u.statusText = "Đang kiểm tra phiên bản mới..."
	u.lastErr = ""
	u.mu.Unlock()

	fail := func(err error) (*ReleaseManifest, error) {
		u.mu.Lock()
		u.inProgress = false
		u.lastErr = err.Error()
		u.statusText = "Cập nhật thất bại"
		u.mu.Unlock()
		return nil, err
	}

	m, err := u.FetchManifest()
	if err != nil {
		return fail(err)
	}
	if m.PCURL == "" {
		return fail(errors.New("Không tìm thấy đường dẫn tải LanShare.exe mới."))
	}

	exePath, err := os.Executable()
	if err != nil {
		return fail(err)
	}
	exePath, _ = filepath.Abs(exePath)
	newPath := exePath + ".new"
	oldPath := exePath + ".old"

	u.mu.Lock()
	u.progressPct = 15
	u.statusText = fmt.Sprintf("Đang tải LanShare v%s...", m.Version)
	u.mu.Unlock()

	client := &http.Client{Timeout: 5 * time.Minute}
	req, err := http.NewRequest("GET", m.PCURL, nil)
	if err != nil {
		return fail(err)
	}
	req.Header.Set("User-Agent", "LanShare-PC/"+AppVersion)
	resp, err := client.Do(req)
	if err != nil {
		return fail(fmt.Errorf("Tải file cập nhật thất bại: %w", err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fail(fmt.Errorf("Không tải được bản mới (HTTP %d)", resp.StatusCode))
	}

	out, err := os.OpenFile(newPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return fail(fmt.Errorf("Không tạo được file tạm cập nhật: %w", err))
	}

	hasher := sha256.New()
	total := resp.ContentLength
	if total <= 0 {
		total = m.PCSize
	}
	var written int64
	buf := make([]byte, 64*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				_ = out.Close()
				_ = os.Remove(newPath)
				return fail(werr)
			}
			_, _ = hasher.Write(buf[:n])
			written += int64(n)
			if total > 0 {
				pct := 15 + int(written*75/total)
				if pct > 90 {
					pct = 90
				}
				u.mu.Lock()
				u.progressPct = pct
				u.mu.Unlock()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = out.Close()
			_ = os.Remove(newPath)
			return fail(rerr)
		}
	}
	_ = out.Close()

	// Verify SHA-256 checksum
	if m.PCSha256 != "" {
		got := hex.EncodeToString(hasher.Sum(nil))
		if !strings.EqualFold(got, strings.TrimSpace(m.PCSha256)) {
			_ = os.Remove(newPath)
			return fail(errors.New("Mã kiểm tra SHA-256 không khớp — hủy cập nhật để bảo vệ máy tính."))
		}
	}

	u.mu.Lock()
	u.progressPct = 95
	u.statusText = "Đang cài đặt và khởi động lại..."
	u.mu.Unlock()

	// On Windows, a running .exe can be renamed, allowing atomic swap!
	_ = os.Remove(oldPath)
	if err := os.Rename(exePath, oldPath); err != nil {
		_ = os.Remove(newPath)
		return fail(fmt.Errorf("Không thể thay thế file đang chạy: %w", err))
	}
	if err := os.Rename(newPath, exePath); err != nil {
		// Rollback if second rename fails
		_ = os.Rename(oldPath, exePath)
		_ = os.Remove(newPath)
		return fail(fmt.Errorf("Không thể hoàn tất cập nhật: %w", err))
	}

	u.mu.Lock()
	u.progressPct = 100
	u.statusText = fmt.Sprintf("Đã cập nhật lên v%s — đang khởi động lại...", m.Version)
	u.mu.Unlock()

	// Give the HTTP response time to reach the browser, then relaunch new binary & exit
	go func() {
		time.Sleep(600 * time.Millisecond)
		if onBeforeExit != nil {
			onBeforeExit()
		}
		time.Sleep(300 * time.Millisecond)
		cmd := exec.Command(exePath, "--silent", "--updated")
		cmd.Dir = filepath.Dir(exePath)
		_ = cmd.Start()
		os.Exit(0)
	}()

	return m, nil
}
