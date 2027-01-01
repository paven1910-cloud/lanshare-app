package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/pbkdf2"
)

const (
	AppName         = "LanShare"
	DefaultPort     = 8888
	DefaultMDNSName = "lanshare"
	MaxHistoryItems = 300
)

var (
	winInvalidChars = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)
	pinRegex        = regexp.MustCompile(`^\d{4}$`)
	winReserved     = map[string]bool{
		"CON": true, "PRN": true, "AUX": true, "NUL": true,
		"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
		"COM6": true, "COM7": true, "COM8": true, "COM9": true,
		"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
		"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
	}
)

type AppConfig struct {
	SaveDir         string `json:"save_dir"`
	SubfolderByDate bool   `json:"subfolder_by_date"`
	Port            int    `json:"port"`
	MDNSName        string `json:"mdns_name"`
	PinEnabled      bool   `json:"pin_enabled"`
	PinSalt         string `json:"pin_salt"`
	PinHash         string `json:"pin_hash"`
	AuthSecret      string `json:"auth_secret"`
	LaptopName      string `json:"laptop_name"`
}

type PublicConfig struct {
	SaveDir         string `json:"save_dir"`
	SubfolderByDate bool   `json:"subfolder_by_date"`
	Port            int    `json:"port"`
	MDNSName        string `json:"mdns_name"`
	PinEnabled      bool   `json:"pin_enabled"`
	HasPin          bool   `json:"has_pin"`
	LaptopName      string `json:"laptop_name"`
}

type SharedItem struct {
	ID           string `json:"id"`
	Kind         string `json:"kind"` // "file" or "text"
	Name         string `json:"name,omitempty"`
	OriginalName string `json:"original_name,omitempty"`
	Size         int64  `json:"size,omitempty"`
	Mime         string `json:"mime,omitempty"`
	IsImage      bool   `json:"is_image,omitempty"`
	FilePath     string `json:"file_path,omitempty"`
	SaveDir      string `json:"save_dir,omitempty"`
	Exists       bool   `json:"exists"`
	Text         string `json:"text,omitempty"`
	IsURL        bool   `json:"is_url,omitempty"`
	SenderName   string `json:"sender_name"`
	SenderType   string `json:"sender_type"`
	CreatedAt    int64  `json:"created_at"`
	SpeedBps     int64  `json:"speed_bps,omitempty"`
}

type FolderPreset struct {
	Label string `json:"label"`
	Path  string `json:"path"`
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func getAppDataDir() string {
	exe, err := os.Executable()
	if err == nil {
		exeDir := filepath.Dir(exe)
		probe := filepath.Join(exeDir, ".lanshare_write_probe")
		if os.WriteFile(probe, []byte("ok"), 0o600) == nil {
			_ = os.Remove(probe)
			return exeDir
		}
	}
	if runtime.GOOS == "windows" {
		if appData := os.Getenv("APPDATA"); appData != "" {
			dir := filepath.Join(appData, AppName)
			_ = os.MkdirAll(dir, 0o755)
			return dir
		}
	}
	home, _ := os.UserHomeDir()
	dir := filepath.Join(home, ".config", "lanshare")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

func getDefaultSaveDir() string {
	home, _ := os.UserHomeDir()
	downloads := filepath.Join(home, "Downloads")
	var target string
	if st, err := os.Stat(downloads); err == nil && st.IsDir() {
		target = filepath.Join(downloads, AppName)
	} else {
		target = filepath.Join(home, AppName)
	}
	_ = os.MkdirAll(target, 0o755)
	if abs, err := filepath.Abs(target); err == nil {
		return abs
	}
	return target
}

func getQuickPresets() []FolderPreset {
	home, _ := os.UserHomeDir()
	candidates := []FolderPreset{
		{Label: "LanShare (Mặc định)", Path: getDefaultSaveDir()},
		{Label: "Downloads", Path: filepath.Join(home, "Downloads")},
		{Label: "Desktop", Path: filepath.Join(home, "Desktop")},
		{Label: "Pictures", Path: filepath.Join(home, "Pictures")},
		{Label: "Documents", Path: filepath.Join(home, "Documents")},
		{Label: "Videos", Path: filepath.Join(home, "Videos")},
	}
	seen := make(map[string]bool)
	var out []FolderPreset
	for _, c := range candidates {
		if st, err := os.Stat(c.Path); err == nil && st.IsDir() {
			abs, err := filepath.Abs(c.Path)
			if err != nil {
				abs = c.Path
			}
			key := strings.ToLower(abs)
			if !seen[key] {
				seen[key] = true
				out = append(out, FolderPreset{Label: c.Label, Path: abs})
			}
		}
	}
	return out
}

func sanitizeFilename(raw string) string {
	normalized := strings.ReplaceAll(raw, "\\", "/")
	parts := strings.Split(normalized, "/")
	name := parts[len(parts)-1]
	name = winInvalidChars.ReplaceAllString(name, "_")
	name = strings.TrimSpace(name)
	name = strings.TrimRight(name, ".")

	if name == "" || name == "." || name == ".." {
		name = fmt.Sprintf("file_%d", time.Now().Unix())
	}

	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if winReserved[strings.ToUpper(stem)] {
		stem = "_" + stem
	}

	runes := []rune(stem)
	if len(runes) > 160 {
		stem = strings.TrimRight(string(runes[:160]), " .")
	}
	extRunes := []rune(ext)
	if len(extRunes) > 32 {
		ext = string(extRunes[:32])
	}
	out := stem + ext
	if out == "" {
		return fmt.Sprintf("file_%d", time.Now().Unix())
	}
	return out
}

func allocateUniquePath(dir, filename string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	safe := sanitizeFilename(filename)
	candidate := filepath.Join(dir, safe)
	if _, err := os.Stat(candidate); os.IsNotExist(err) {
		return candidate, nil
	}
	ext := filepath.Ext(safe)
	stem := strings.TrimSuffix(safe, ext)
	for i := 1; i < 100000; i++ {
		numbered := fmt.Sprintf("%s (%d)%s", stem, i, ext)
		candidate = filepath.Join(dir, numbered)
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate, nil
		}
	}
	return filepath.Join(dir, fmt.Sprintf("%s_%s%s", stem, randomHex(4), ext)), nil
}

func hashPin(pin, salt string) string {
	dk := pbkdf2.Key([]byte(pin), []byte(salt), 120000, 32, sha256.New)
	return hex.EncodeToString(dk)
}

type ConfigManager struct {
	mu          sync.RWMutex
	dataDir     string
	configPath  string
	historyPath string
	cfg         AppConfig
	history     []SharedItem
}

func NewConfigManager(dataDir string) *ConfigManager {
	if dataDir == "" {
		dataDir = getAppDataDir()
	}
	_ = os.MkdirAll(dataDir, 0o755)
	cm := &ConfigManager{
		dataDir:     dataDir,
		configPath:  filepath.Join(dataDir, "config.json"),
		historyPath: filepath.Join(dataDir, "history.json"),
	}
	cm.loadConfig()
	cm.loadHistory()
	return cm
}

func (cm *ConfigManager) defaultConfig() AppConfig {
	host, _ := os.Hostname()
	laptopName := host
	if runtime.GOOS == "windows" && (laptopName == "" || strings.HasPrefix(strings.ToUpper(laptopName), "DESKTOP-")) {
		laptopName = "ThinkPad X1 Carbon"
	}
	if laptopName == "" {
		laptopName = "ThinkPad X1 Carbon"
	}
	return AppConfig{
		SaveDir:         getDefaultSaveDir(),
		SubfolderByDate: false,
		Port:            DefaultPort,
		MDNSName:        DefaultMDNSName,
		PinEnabled:      false,
		PinSalt:         randomHex(16),
		PinHash:         "",
		AuthSecret:      randomHex(32),
		LaptopName:      laptopName,
	}
}

func (cm *ConfigManager) writeJSON(path string, v any) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		_ = os.Rename(tmp, path)
	}
}

func (cm *ConfigManager) loadConfig() {
	cfg := cm.defaultConfig()
	if raw, err := os.ReadFile(cm.configPath); err == nil {
		_ = json.Unmarshal(raw, &cfg)
	}
	if cfg.Port <= 0 || cfg.Port > 65535 {
		cfg.Port = DefaultPort
	}
	if strings.TrimSpace(cfg.MDNSName) == "" {
		cfg.MDNSName = DefaultMDNSName
	}
	if cfg.AuthSecret == "" {
		cfg.AuthSecret = randomHex(32)
	}
	if cfg.PinSalt == "" {
		cfg.PinSalt = randomHex(16)
	}
	if cfg.SaveDir == "" {
		cfg.SaveDir = getDefaultSaveDir()
	}
	if err := os.MkdirAll(cfg.SaveDir, 0o755); err != nil {
		cfg.SaveDir = getDefaultSaveDir()
	} else if abs, err := filepath.Abs(cfg.SaveDir); err == nil {
		cfg.SaveDir = abs
	}
	cm.cfg = cfg
	cm.writeJSON(cm.configPath, cm.cfg)
}

func (cm *ConfigManager) loadHistory() {
	raw, err := os.ReadFile(cm.historyPath)
	if err != nil {
		cm.history = []SharedItem{}
		return
	}
	var items []SharedItem
	if err := json.Unmarshal(raw, &items); err != nil {
		cm.history = []SharedItem{}
		return
	}
	if len(items) > MaxHistoryItems {
		items = items[:MaxHistoryItems]
	}
	cm.history = items
}

func (cm *ConfigManager) GetPublicConfig() PublicConfig {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return PublicConfig{
		SaveDir:         cm.cfg.SaveDir,
		SubfolderByDate: cm.cfg.SubfolderByDate,
		Port:            cm.cfg.Port,
		MDNSName:        cm.cfg.MDNSName,
		PinEnabled:      cm.cfg.PinEnabled,
		HasPin:          cm.cfg.PinHash != "",
		LaptopName:      cm.cfg.LaptopName,
	}
}

func (cm *ConfigManager) Port() int {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return cm.cfg.Port
}

func (cm *ConfigManager) MDNSName() string {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return cm.cfg.MDNSName
}

func (cm *ConfigManager) LaptopName() string {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return cm.cfg.LaptopName
}

func (cm *ConfigManager) SaveDir() string {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return cm.cfg.SaveDir
}

func (cm *ConfigManager) PinEnabled() bool {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return cm.cfg.PinEnabled
}

func (cm *ConfigManager) TargetSaveDir() (string, error) {
	cm.mu.RLock()
	base := cm.cfg.SaveDir
	byDate := cm.cfg.SubfolderByDate
	cm.mu.RUnlock()

	target := base
	if byDate {
		target = filepath.Join(base, time.Now().Format("2006-01-02"))
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return "", err
	}
	return target, nil
}

func (cm *ConfigManager) UpdateSaveDir(newPath string, createIfMissing bool) (string, error) {
	clean := strings.TrimSpace(newPath)
	if clean == "" {
		return "", errors.New("Đường dẫn thư mục không được để trống.")
	}
	if strings.HasPrefix(clean, "~") {
		if home, err := os.UserHomeDir(); err == nil {
			clean = filepath.Join(home, strings.TrimPrefix(clean, "~"))
		}
	}
	if !filepath.IsAbs(clean) {
		return "", errors.New("Đường dẫn phải là đường dẫn tuyệt đối (ví dụ: D:\\LanShare).")
	}
	st, err := os.Stat(clean)
	if err != nil {
		if os.IsNotExist(err) && createIfMissing {
			if mkErr := os.MkdirAll(clean, 0o755); mkErr != nil {
				return "", fmt.Errorf("Không thể tạo thư mục: %w", mkErr)
			}
		} else {
			return "", errors.New("Thư mục không tồn tại.")
		}
	} else if !st.IsDir() {
		return "", errors.New("Đường dẫn được chọn không phải là thư mục.")
	}

	probe := filepath.Join(clean, ".lanshare_probe_"+randomHex(4))
	if err := os.WriteFile(probe, []byte("ok"), 0o600); err != nil {
		return "", fmt.Errorf("Không có quyền ghi vào thư mục này: %w", err)
	}
	_ = os.Remove(probe)

	abs, err := filepath.Abs(clean)
	if err != nil {
		abs = clean
	}
	cm.mu.Lock()
	cm.cfg.SaveDir = abs
	cm.writeJSON(cm.configPath, cm.cfg)
	cm.mu.Unlock()
	return abs, nil
}

func (cm *ConfigManager) SetSubfolderByDate(enabled bool) {
	cm.mu.Lock()
	cm.cfg.SubfolderByDate = enabled
	cm.writeJSON(cm.configPath, cm.cfg)
	cm.mu.Unlock()
}

func (cm *ConfigManager) SetLaptopName(name string) {
	clean := strings.TrimSpace(name)
	runes := []rune(clean)
	if len(runes) > 48 {
		clean = string(runes[:48])
	}
	if clean == "" {
		clean = "ThinkPad X1 Carbon"
	}
	cm.mu.Lock()
	cm.cfg.LaptopName = clean
	cm.writeJSON(cm.configPath, cm.cfg)
	cm.mu.Unlock()
}

func (cm *ConfigManager) ConfigurePin(enabled bool, pin string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	if enabled {
		if pin != "" {
			if !pinRegex.MatchString(pin) {
				return errors.New("Mã PIN phải gồm đúng 4 chữ số (0-9).")
			}
			salt := randomHex(16)
			cm.cfg.PinSalt = salt
			cm.cfg.PinHash = hashPin(pin, salt)
		} else if cm.cfg.PinHash == "" {
			return errors.New("Vui lòng nhập mã PIN 4 số trước khi bật bảo vệ.")
		}
		cm.cfg.PinEnabled = true
	} else {
		cm.cfg.PinEnabled = false
	}
	cm.writeJSON(cm.configPath, cm.cfg)
	return nil
}

func (cm *ConfigManager) VerifyPin(pin string) bool {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	if !cm.cfg.PinEnabled {
		return true
	}
	if cm.cfg.PinHash == "" || !pinRegex.MatchString(pin) {
		return false
	}
	candidate := hashPin(pin, cm.cfg.PinSalt)
	return hmac.Equal([]byte(candidate), []byte(cm.cfg.PinHash))
}

func (cm *ConfigManager) CreateAuthToken() string {
	cm.mu.RLock()
	secret := cm.cfg.AuthSecret
	pinPrefix := cm.cfg.PinHash
	if len(pinPrefix) > 16 {
		pinPrefix = pinPrefix[:16]
	}
	cm.mu.RUnlock()

	issued := strconv.FormatInt(time.Now().Unix(), 10)
	payload := issued + ":" + pinPrefix
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(payload))
	return issued + "." + hex.EncodeToString(mac.Sum(nil))
}

func (cm *ConfigManager) VerifyAuthToken(token string) bool {
	cm.mu.RLock()
	enabled := cm.cfg.PinEnabled
	secret := cm.cfg.AuthSecret
	pinPrefix := cm.cfg.PinHash
	if len(pinPrefix) > 16 {
		pinPrefix = pinPrefix[:16]
	}
	cm.mu.RUnlock()

	if !enabled {
		return true
	}
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 {
		return false
	}
	issued, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return false
	}
	if time.Now().Unix()-issued > 30*86400 {
		return false
	}
	payload := parts[0] + ":" + pinPrefix
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(payload))
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(parts[1]), []byte(expected))
}

func (cm *ConfigManager) ListItems() []SharedItem {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	out := make([]SharedItem, len(cm.history))
	for i, it := range cm.history {
		if it.Kind == "file" && it.FilePath != "" {
			st, err := os.Stat(it.FilePath)
			it.Exists = err == nil && !st.IsDir()
		} else {
			it.Exists = true
		}
		out[i] = it
	}
	return out
}

func (cm *ConfigManager) GetItem(id string) (SharedItem, bool) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	for _, it := range cm.history {
		if it.ID == id {
			return it, true
		}
	}
	return SharedItem{}, false
}

func (cm *ConfigManager) AddItem(it SharedItem) SharedItem {
	cm.mu.Lock()
	cm.history = append([]SharedItem{it}, cm.history...)
	if len(cm.history) > MaxHistoryItems {
		cm.history = cm.history[:MaxHistoryItems]
	}
	cm.writeJSON(cm.historyPath, cm.history)
	cm.mu.Unlock()
	return it
}

func (cm *ConfigManager) RemoveItem(id string, deleteFile bool) (SharedItem, bool) {
	cm.mu.Lock()
	var removed SharedItem
	found := false
	next := make([]SharedItem, 0, len(cm.history))
	for _, it := range cm.history {
		if it.ID == id {
			removed = it
			found = true
		} else {
			next = append(next, it)
		}
	}
	if found {
		cm.history = next
		cm.writeJSON(cm.historyPath, cm.history)
	}
	cm.mu.Unlock()

	if found && deleteFile && removed.Kind == "file" && removed.FilePath != "" {
		_ = os.Remove(removed.FilePath)
	}
	return removed, found
}

func (cm *ConfigManager) ClearHistory(deleteFiles bool) int {
	cm.mu.Lock()
	old := cm.history
	cm.history = []SharedItem{}
	cm.writeJSON(cm.historyPath, cm.history)
	cm.mu.Unlock()

	if deleteFiles {
		for _, it := range old {
			if it.Kind == "file" && it.FilePath != "" {
				_ = os.Remove(it.FilePath)
			}
		}
	}
	return len(old)
}
