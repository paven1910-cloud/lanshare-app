package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	qrcode "github.com/skip2/go-qrcode"
	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	authCookieName = "lanshare_auth"
	thumbMaxSide   = 360
)

var imageExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true, ".bmp": true,
}

type FolderEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type DeviceClient struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	IP          string `json:"ip"`
	ConnectedAt int64  `json:"connected_at"`
}

type WSHub struct {
	mu      sync.RWMutex
	clients map[*websocket.Conn]DeviceClient
	writeMu map[*websocket.Conn]*sync.Mutex
}

func NewWSHub() *WSHub {
	return &WSHub{
		clients: make(map[*websocket.Conn]DeviceClient),
		writeMu: make(map[*websocket.Conn]*sync.Mutex),
	}
}

func (h *WSHub) Register(conn *websocket.Conn, dev DeviceClient) {
	h.mu.Lock()
	h.clients[conn] = dev
	h.writeMu[conn] = &sync.Mutex{}
	h.mu.Unlock()
	h.BroadcastDevices()
}

func (h *WSHub) Unregister(conn *websocket.Conn) {
	h.mu.Lock()
	_, existed := h.clients[conn]
	delete(h.clients, conn)
	delete(h.writeMu, conn)
	h.mu.Unlock()
	if existed {
		h.BroadcastDevices()
	}
}

// Devices returns deduplicated connected devices (avoiding duplicate chips when user opens 2 tabs on ThinkPad).
func (h *WSHub) Devices() []DeviceClient {
	h.mu.RLock()
	defer h.mu.RUnlock()
	seen := make(map[string]bool)
	out := make([]DeviceClient, 0, len(h.clients))
	for _, d := range h.clients {
		key := d.Type + "|" + d.Name + "|" + d.IP
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Type != out[j].Type {
			return out[i].Type < out[j].Type
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (h *WSHub) Broadcast(event string, data any) {
	payload, err := json.Marshal(map[string]any{"event": event, "data": data})
	if err != nil {
		return
	}
	h.mu.RLock()
	type entry struct {
		c *websocket.Conn
		m *sync.Mutex
	}
	list := make([]entry, 0, len(h.clients))
	for c := range h.clients {
		list = append(list, entry{c: c, m: h.writeMu[c]})
	}
	h.mu.RUnlock()

	var stale []*websocket.Conn
	for _, e := range list {
		e.m.Lock()
		_ = e.c.SetWriteDeadline(time.Now().Add(8 * time.Second))
		werr := e.c.WriteMessage(websocket.TextMessage, payload)
		e.m.Unlock()
		if werr != nil {
			stale = append(stale, e.c)
		}
	}
	for _, c := range stale {
		_ = c.Close()
		h.Unregister(c)
	}
}

func (h *WSHub) BroadcastDevices() {
	h.Broadcast("devices_updated", map[string]any{"devices": h.Devices()})
}

func detectDeviceInfo(userAgent, clientIP, laptopName string) (string, string) {
	if isLocalhostIP(clientIP) {
		return laptopName, "laptop"
	}
	ua := strings.ToLower(userAgent)
	switch {
	case strings.Contains(ua, "lanshare-android"):
		return "Samsung Galaxy S25 (App)", "phone"
	case strings.Contains(ua, "sm-s93"):
		return "Samsung Galaxy S25", "phone"
	case strings.Contains(ua, "samsung") || strings.Contains(ua, "sm-"):
		return "Samsung Galaxy", "phone"
	case strings.Contains(ua, "iphone"):
		return "iPhone", "phone"
	case strings.Contains(ua, "ipad"):
		return "iPad", "phone"
	case strings.Contains(ua, "android"):
		return "Điện thoại Android", "phone"
	case strings.Contains(ua, "windows"):
		return "Máy tính Windows", "laptop"
	case strings.Contains(ua, "macintosh") || strings.Contains(ua, "mac os"):
		return "MacBook / macOS", "laptop"
	default:
		return fmt.Sprintf("Thiết bị (%s)", clientIP), "other"
	}
}

func makeContentDisposition(filename string) string {
	var ascii strings.Builder
	for _, r := range filename {
		if r >= 32 && r < 127 && r != '"' && r != '\\' && r != ';' {
			ascii.WriteRune(r)
		} else {
			ascii.WriteByte('_')
		}
	}
	fallback := ascii.String()
	if fallback == "" {
		fallback = "download"
	}
	quoted := url.PathEscape(filename)
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, fallback, quoted)
}

func generateThumbnailJPEG(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	src, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("invalid image bounds")
	}

	nw, nh := w, h
	if w > thumbMaxSide || h > thumbMaxSide {
		if w >= h {
			nw = thumbMaxSide
			nh = max(1, h*thumbMaxSide/w)
		} else {
			nh = thumbMaxSide
			nw = max(1, w*thumbMaxSide/h)
		}
	}

	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	draw.BiLinear.Scale(dst, dst.Bounds(), src, bounds, draw.Over, nil)

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 78}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type Server struct {
	cfg           *ConfigManager
	disc          *DiscoveryService
	hub           *WSHub
	updater       *Updater
	port          int
	uploadMu      sync.Mutex
	pinMu         sync.Mutex
	pinAttempts   map[string][]time.Time
	onBeforeExit  func()
	staticSubFS   fs.FS
	upgrader      websocket.Upgrader
}

func NewServer(cfg *ConfigManager, disc *DiscoveryService, updater *Updater, port int, onBeforeExit func()) *Server {
	sub, _ := fs.Sub(embeddedStatic, "static")
	return &Server{
		cfg:          cfg,
		disc:         disc,
		hub:          NewWSHub(),
		updater:      updater,
		port:         port,
		pinAttempts:  make(map[string][]time.Time),
		onBeforeExit: onBeforeExit,
		staticSubFS:  sub,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  4096,
			WriteBufferSize: 4096,
			CheckOrigin: func(r *http.Request) bool {
				return isPrivateOrLocalIP(r.RemoteAddr)
			},
		},
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"detail": msg})
}

func (s *Server) isAuthorized(r *http.Request) bool {
	if !s.cfg.PinEnabled() {
		return true
	}
	if isLocalhostIP(r.RemoteAddr) {
		return true
	}
	c, err := r.Cookie(authCookieName)
	if err != nil {
		return false
	}
	return s.cfg.VerifyAuthToken(c.Value)
}

func (s *Server) requireAuth(w http.ResponseWriter, r *http.Request) bool {
	if !s.isAuthorized(r) {
		writeErr(w, http.StatusUnauthorized, "Cần nhập mã PIN 4 số để truy cập.")
		return false
	}
	return true
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Static PWA & Web UI
	staticServer := http.StripPrefix("/static/", http.FileServer(http.FS(s.staticSubFS)))
	mux.Handle("/static/", staticServer)

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		data, err := fs.ReadFile(s.staticSubFS, "index.html")
		if err != nil {
			http.Error(w, "UI missing", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(data)
	})

	mux.HandleFunc("/manifest.json", func(w http.ResponseWriter, r *http.Request) {
		data, err := fs.ReadFile(s.staticSubFS, "manifest.json")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/manifest+json")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(data)
	})

	mux.HandleFunc("/sw.js", func(w http.ResponseWriter, r *http.Request) {
		data, err := fs.ReadFile(s.staticSubFS, "sw.js")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/javascript")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Service-Worker-Allowed", "/")
		_, _ = w.Write(data)
	})

	// Fast discovery ping for Android APK
	mux.HandleFunc("/api/ping", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"app":     AppName,
			"name":    s.cfg.LaptopName(),
			"version": AppVersion,
			"port":    s.port,
			"ip":      getPrimaryLANIP(),
		})
	})

	// Auth endpoints
	mux.HandleFunc("/api/auth/status", s.handleAuthStatus)
	mux.HandleFunc("/api/auth/verify", s.handleAuthVerify)
	mux.HandleFunc("/api/auth/logout", s.handleAuthLogout)

	// Info & QR
	mux.HandleFunc("/api/info", s.handleInfo)
	mux.HandleFunc("/api/qr.png", s.handleQR)
	mux.HandleFunc("/api/qr.svg", s.handleQR) // Serves crisp PNG seamlessly in <img src>

	// Items, Upload, Download, Thumb, ZIP
	mux.HandleFunc("/api/items", s.handleItems)
	mux.HandleFunc("/api/items/clear", s.handleClearItems)
	mux.HandleFunc("/api/items/", s.handleItemDelete)
	mux.HandleFunc("/api/upload", s.handleUpload)
	mux.HandleFunc("/api/text", s.handleTextShare)
	mux.HandleFunc("/api/download/", s.handleDownload)
	mux.HandleFunc("/api/thumb/", s.handleThumb)
	mux.HandleFunc("/api/download-zip", s.handleDownloadZip)

	// Storage folder, Settings, PIN, Firewall
	mux.HandleFunc("/api/browse-folders", s.handleBrowseFolders)
	mux.HandleFunc("/api/mkdir", s.handleMkdir)
	mux.HandleFunc("/api/config/save-dir", s.handleUpdateSaveDir)
	mux.HandleFunc("/api/pick-folder-native", s.handlePickNative)
	mux.HandleFunc("/api/open-folder", s.handleOpenFolder)
	mux.HandleFunc("/api/config/settings", s.handleUpdateSettings)
	mux.HandleFunc("/api/config/pin", s.handleUpdatePin)
	mux.HandleFunc("/api/firewall/setup", s.handleFirewallSetup)

	// 1-Click Auto-Update endpoints
	mux.HandleFunc("/api/update/check", s.handleUpdateCheck)
	mux.HandleFunc("/api/update/status", s.handleUpdateStatus)
	mux.HandleFunc("/api/update/apply", s.handleUpdateApply)

	// WebSocket
	mux.HandleFunc("/ws", s.handleWS)

	// Wrap everything in LAN-only guard middleware
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isPrivateOrLocalIP(r.RemoteAddr) {
			writeErr(w, http.StatusForbidden, "LanShare chỉ cho phép kết nối trong mạng Wi-Fi nội bộ (LAN).")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"pin_enabled":   s.cfg.PinEnabled(),
		"authenticated": s.isAuthorized(r),
		"is_localhost":  isLocalhostIP(r.RemoteAddr),
	})
}

func (s *Server) handleAuthVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	clientIP := parseClientIP(r.RemoteAddr)
	now := time.Now()

	s.pinMu.Lock()
	var recent []time.Time
	for _, t := range s.pinAttempts[clientIP] {
		if now.Sub(t) < time.Minute {
			recent = append(recent, t)
		}
	}
	s.pinAttempts[clientIP] = recent
	if len(recent) >= 10 {
		s.pinMu.Unlock()
		writeErr(w, http.StatusTooManyRequests, "Bạn đã nhập sai quá nhiều lần. Vui lòng thử lại sau 1 phút.")
		return
	}
	s.pinMu.Unlock()

	var body struct {
		Pin string `json:"pin"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "Dữ liệu không hợp lệ.")
		return
	}

	if !s.cfg.VerifyPin(body.Pin) {
		s.pinMu.Lock()
		s.pinAttempts[clientIP] = append(s.pinAttempts[clientIP], now)
		s.pinMu.Unlock()
		writeErr(w, http.StatusUnauthorized, "Mã PIN không đúng.")
		return
	}

	s.pinMu.Lock()
	delete(s.pinAttempts, clientIP)
	s.pinMu.Unlock()

	token := s.cfg.CreateAuthToken()
	http.SetCookie(w, &http.Cookie{
		Name:     authCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   30 * 86400,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     authCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	if s.disc != nil {
		s.disc.RefreshIfNeeded(false)
	}
	pub := s.cfg.GetPublicConfig()
	primaryIP := getPrimaryLANIP()
	allIPs := getAllLANIPs()
	ipURLs := make([]string, 0, len(allIPs))
	for _, ip := range allIPs {
		ipURLs = append(ipURLs, fmt.Sprintf("http://%s:%d", ip, s.port))
	}
	primaryIPURL := fmt.Sprintf("http://%s:%d", primaryIP, s.port)

	mdnsActive, mdnsErr := false, ""
	mdnsURL := fmt.Sprintf("http://%s.local:%d", pub.MDNSName, s.port)
	if s.disc != nil {
		mdnsActive, mdnsErr = s.disc.MDNSStatus()
		mdnsURL = s.disc.MDNSURL()
	}

	primaryURL := primaryIPURL
	if mdnsActive {
		primaryURL = mdnsURL
	}

	clientIP := parseClientIP(r.RemoteAddr)
	devName, devType := detectDeviceInfo(r.Header.Get("User-Agent"), clientIP, pub.LaptopName)

	writeJSON(w, http.StatusOK, map[string]any{
		"app":          AppName,
		"version":      AppVersion,
		"github_repo":  GitHubRepo,
		"os":           runtime.GOOS,
		"is_windows":   isWindowsOS(),
		"is_localhost": isLocalhostIP(r.RemoteAddr),
		"client_device": map[string]string{
			"name": devName,
			"type": devType,
			"ip":   clientIP,
		},
		"config": pub,
		"network": map[string]any{
			"primary_ip":  primaryIP,
			"primary_url": primaryURL,
			"ip_url":      primaryIPURL,
			"ip_urls":     ipURLs,
			"mdns_url":    mdnsURL,
			"mdns_active": mdnsActive,
			"mdns_error":  mdnsErr,
		},
		"presets": getQuickPresets(),
		"devices": s.hub.Devices(),
		"autostart": map[string]bool{
			"supported": isAutostartSupported(),
			"enabled":   isAutostartEnabled(),
		},
	})
}

func (s *Server) handleQR(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	target := r.URL.Query().Get("url")
	parsed, err := url.Parse(target)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || len(target) > 256 {
		writeErr(w, http.StatusBadRequest, "URL không hợp lệ.")
		return
	}
	pngBytes, err := qrcode.Encode(target, qrcode.Medium, 320)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "Không tạo được mã QR.")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=300")
	_, _ = w.Write(pngBytes)
}

func (s *Server) handleItems(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": s.cfg.ListItems()})
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}

	rawName := r.Header.Get("X-File-Name")
	if rawName == "" {
		writeErr(w, http.StatusBadRequest, "Thiếu tên file (X-File-Name).")
		return
	}
	decodedName, err := url.PathUnescape(rawName)
	if err != nil {
		decodedName = rawName
	}
	cleanName := sanitizeFilename(decodedName)

	clientIP := parseClientIP(r.RemoteAddr)
	defaultName, defaultType := detectDeviceInfo(r.Header.Get("User-Agent"), clientIP, s.cfg.LaptopName())
	senderName, _ := url.PathUnescape(r.Header.Get("X-Sender-Name"))
	senderName = strings.TrimSpace(senderName)
	if senderName == "" {
		senderName = defaultName
	}
	senderType := strings.TrimSpace(r.Header.Get("X-Sender-Type"))
	if senderType != "laptop" && senderType != "phone" && senderType != "other" {
		senderType = defaultType
	}

	targetDir, err := s.cfg.TargetSaveDir()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Sprintf("Không tạo được thư mục lưu: %v", err))
		return
	}

	partPath := filepath.Join(targetDir, ".lanshare_"+randomHex(12)+".part")
	out, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Sprintf("Không ghi được file: %v", err))
		return
	}

	started := time.Now()
	buf := make([]byte, 256*1024) // O(1) RAM 256KB streaming buffer
	written, copyErr := io.CopyBuffer(out, r.Body, buf)
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(partPath)
		writeErr(w, http.StatusInternalServerError, "Truyền tệp bị gián đoạn hoặc đã bị hủy.")
		return
	}

	s.uploadMu.Lock()
	finalPath, allocErr := allocateUniquePath(targetDir, cleanName)
	if allocErr == nil {
		allocErr = os.Rename(partPath, finalPath)
	}
	s.uploadMu.Unlock()

	if allocErr != nil {
		_ = os.Remove(partPath)
		writeErr(w, http.StatusInternalServerError, fmt.Sprintf("Không thể hoàn tất lưu file: %v", allocErr))
		return
	}

	elapsed := time.Since(started).Seconds()
	if elapsed < 0.001 {
		elapsed = 0.001
	}

	ext := strings.ToLower(filepath.Ext(finalPath))
	mimeType := mime.TypeByExtension(ext)
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	item := SharedItem{
		ID:           randomHex(16),
		Kind:         "file",
		Name:         filepath.Base(finalPath),
		OriginalName: decodedName,
		Size:         written,
		Mime:         mimeType,
		IsImage:      imageExts[ext],
		FilePath:     finalPath,
		SaveDir:      filepath.Dir(finalPath),
		Exists:       true,
		SenderName:   senderName,
		SenderType:   senderType,
		CreatedAt:    time.Now().Unix(),
		SpeedBps:     int64(float64(written) / elapsed),
	}

	saved := s.cfg.AddItem(item)
	s.hub.Broadcast("item_added", saved)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": saved})
}

func (s *Server) handleTextShare(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}

	var body struct {
		Text       string `json:"text"`
		SenderName string `json:"sender_name"`
		SenderType string `json:"sender_type"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 512*1024)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "Dữ liệu không hợp lệ.")
		return
	}
	text := strings.TrimSpace(body.Text)
	if text == "" {
		writeErr(w, http.StatusBadRequest, "Nội dung không được để trống.")
		return
	}
	if len([]rune(text)) > 200000 {
		writeErr(w, http.StatusBadRequest, "Nội dung văn bản quá dài.")
		return
	}

	clientIP := parseClientIP(r.RemoteAddr)
	defaultName, defaultType := detectDeviceInfo(r.Header.Get("User-Agent"), clientIP, s.cfg.LaptopName())
	senderName := strings.TrimSpace(body.SenderName)
	if senderName == "" {
		senderName = defaultName
	}
	senderType := body.SenderType
	if senderType != "laptop" && senderType != "phone" && senderType != "other" {
		senderType = defaultType
	}

	isURL := (strings.HasPrefix(text, "http://") || strings.HasPrefix(text, "https://")) && !strings.ContainsAny(text, " \n\r\t")
	item := SharedItem{
		ID:         randomHex(16),
		Kind:       "text",
		Text:       text,
		IsURL:      isURL,
		Exists:     true,
		SenderName: senderName,
		SenderType: senderType,
		CreatedAt:  time.Now().Unix(),
	}
	saved := s.cfg.AddItem(item)
	s.hub.Broadcast("item_added", saved)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": saved})
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/download/")
	item, ok := s.cfg.GetItem(id)
	if !ok || item.Kind != "file" {
		writeErr(w, http.StatusNotFound, "Không tìm thấy tệp.")
		return
	}
	f, err := os.Open(item.FilePath)
	if err != nil {
		writeErr(w, http.StatusNotFound, "Tệp không còn tồn tại trên máy tính.")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		writeErr(w, http.StatusNotFound, "Tệp không hợp lệ.")
		return
	}

	w.Header().Set("Content-Type", item.Mime)
	w.Header().Set("Content-Disposition", makeContentDisposition(item.Name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, item.Name, st.ModTime(), f)
}

func (s *Server) handleThumb(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/thumb/")
	item, ok := s.cfg.GetItem(id)
	if !ok || item.Kind != "file" || !item.IsImage {
		writeErr(w, http.StatusNotFound, "Không có ảnh xem trước.")
		return
	}
	thumb, err := generateThumbnailJPEG(item.FilePath)
	if err != nil {
		writeErr(w, http.StatusUnsupportedMediaType, "Không thể tạo ảnh thu nhỏ.")
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(thumb)
}

// handleDownloadZip streams a ZIP_STORED archive directly to the HTTP response with zero disk temp file.
func (s *Server) handleDownloadZip(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	idsParam := r.URL.Query().Get("ids")
	if idsParam == "" {
		idsParam = "all"
	}
	all := s.cfg.ListItems()
	var selected []SharedItem
	if idsParam == "all" {
		for _, it := range all {
			if it.Kind == "file" && it.Exists {
				selected = append(selected, it)
			}
		}
	} else {
		wanted := make(map[string]bool)
		for _, part := range strings.Split(idsParam, ",") {
			if p := strings.TrimSpace(part); p != "" {
				wanted[p] = true
			}
		}
		for _, it := range all {
			if it.Kind == "file" && it.Exists && wanted[it.ID] {
				selected = append(selected, it)
			}
		}
	}
	if len(selected) == 0 {
		writeErr(w, http.StatusNotFound, "Không có tệp hợp lệ để tải về.")
		return
	}

	zipName := fmt.Sprintf("LanShare_%s.zip", time.Now().Format("20060102_150405"))
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", makeContentDisposition(zipName))

	zw := zip.NewWriter(w)
	defer zw.Close()

	used := make(map[string]int)
	buf := make([]byte, 256*1024)
	for _, it := range selected {
		f, err := os.Open(it.FilePath)
		if err != nil {
			continue
		}
		st, err := f.Stat()
		if err != nil || st.IsDir() {
			_ = f.Close()
			continue
		}
		arcName := it.Name
		if count, exists := used[arcName]; exists {
			count++
			used[arcName] = count
			ext := filepath.Ext(arcName)
			stem := strings.TrimSuffix(arcName, ext)
			arcName = fmt.Sprintf("%s (%d)%s", stem, count, ext)
		} else {
			used[arcName] = 0
		}
		hdr, err := zip.FileInfoHeader(st)
		if err == nil {
			hdr.Name = arcName
			hdr.Method = zip.Store
			if entryW, err := zw.CreateHeader(hdr); err == nil {
				_, _ = io.CopyBuffer(entryW, f, buf)
			}
		}
		_ = f.Close()
	}
}

func (s *Server) handleItemDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/items/")
	delFile := r.URL.Query().Get("delete_file") == "true"
	if _, ok := s.cfg.RemoveItem(id, delFile); !ok {
		writeErr(w, http.StatusNotFound, "Không tìm thấy mục cần xóa.")
		return
	}
	s.hub.Broadcast("item_deleted", map[string]any{"id": id, "delete_file": delFile})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleClearItems(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}
	delFiles := r.URL.Query().Get("delete_files") == "true"
	count := s.cfg.ClearHistory(delFiles)
	s.hub.Broadcast("history_cleared", map[string]int{"count": count})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": count})
}

func (s *Server) handleBrowseFolders(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	pathStr := strings.TrimSpace(r.URL.Query().Get("path"))
	if pathStr == "" {
		if isWindowsOS() {
			writeJSON(w, http.StatusOK, map[string]any{
				"current": "",
				"parent":  nil,
				"entries": listRootEntries(),
			})
			return
		}
		pathStr = "/"
	}

	st, err := os.Stat(pathStr)
	if err != nil || !st.IsDir() {
		writeErr(w, http.StatusBadRequest, "Thư mục không tồn tại.")
		return
	}
	resolved, _ := filepath.Abs(pathStr)
	parent := filepath.Dir(resolved)
	var parentVal any
	if isWindowsOS() && parent == resolved {
		parentVal = "" // Go back up to drive list C:\, D:\
	} else if parent == resolved {
		parentVal = nil
	} else {
		parentVal = parent
	}

	dirEntries, err := os.ReadDir(resolved)
	if err != nil {
		writeErr(w, http.StatusForbidden, "Không có quyền truy cập thư mục này.")
		return
	}
	entries := make([]FolderEntry, 0, len(dirEntries))
	for _, de := range dirEntries {
		if !de.IsDir() || strings.HasPrefix(de.Name(), ".") {
			continue
		}
		entries = append(entries, FolderEntry{
			Name: de.Name(),
			Path: filepath.Join(resolved, de.Name()),
		})
		if len(entries) >= 300 {
			break
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"current": resolved,
		"parent":  parentVal,
		"entries": entries,
	})
}

func (s *Server) handleMkdir(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}
	var body struct {
		Parent string `json:"parent"`
		Name   string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "Dữ liệu không hợp lệ.")
		return
	}
	st, err := os.Stat(body.Parent)
	if err != nil || !st.IsDir() {
		writeErr(w, http.StatusBadRequest, "Thư mục cha không tồn tại.")
		return
	}
	safeSub := sanitizeFilename(body.Name)
	if safeSub == "" || safeSub == "." || safeSub == ".." {
		writeErr(w, http.StatusBadRequest, "Tên thư mục không hợp lệ.")
		return
	}
	newDir := filepath.Join(body.Parent, safeSub)
	if err := os.MkdirAll(newDir, 0o755); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("Không thể tạo thư mục: %v", err))
		return
	}
	abs, _ := filepath.Abs(newDir)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": abs})
}

func (s *Server) handleUpdateSaveDir(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}
	var body struct {
		Path            string `json:"path"`
		CreateIfMissing bool   `json:"create_if_missing"`
	}
	body.CreateIfMissing = true
	if err := json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "Dữ liệu không hợp lệ.")
		return
	}
	resolved, err := s.cfg.UpdateSaveDir(body.Path, body.CreateIfMissing)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	pub := s.cfg.GetPublicConfig()
	s.hub.Broadcast("config_updated", pub)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "save_dir": resolved, "config": pub})
}

func (s *Server) handlePickNative(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}
	selected, err := pickFolderNative(s.cfg.SaveDir())
	if err != nil || selected == "" {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": false, "cancelled": true})
		return
	}
	resolved, err := s.cfg.UpdateSaveDir(selected, true)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	pub := s.cfg.GetPublicConfig()
	s.hub.Broadcast("config_updated", pub)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "save_dir": resolved, "config": pub})
}

func (s *Server) handleOpenFolder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}
	targetDir := s.cfg.SaveDir()
	selectFile := ""
	if itemID := r.URL.Query().Get("item_id"); itemID != "" {
		if item, ok := s.cfg.GetItem(itemID); ok {
			if item.FilePath != "" {
				if st, err := os.Stat(item.FilePath); err == nil && !st.IsDir() {
					selectFile = item.FilePath
					targetDir = filepath.Dir(item.FilePath)
				}
			}
			if selectFile == "" && item.SaveDir != "" {
				if st, err := os.Stat(item.SaveDir); err == nil && st.IsDir() {
					targetDir = item.SaveDir
				}
			}
		}
	}
	_ = os.MkdirAll(targetDir, 0o755)
	if err := openFolderInOS(targetDir, selectFile); err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Sprintf("Không thể mở thư mục: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": targetDir})
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}
	var body struct {
		SubfolderByDate *bool   `json:"subfolder_by_date"`
		LaptopName      *string `json:"laptop_name"`
		Autostart       *bool   `json:"autostart"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "Dữ liệu không hợp lệ.")
		return
	}
	if body.SubfolderByDate != nil {
		s.cfg.SetSubfolderByDate(*body.SubfolderByDate)
	}
	if body.LaptopName != nil {
		s.cfg.SetLaptopName(*body.LaptopName)
	}
	var autoRes any
	if body.Autostart != nil && isAutostartSupported() {
		res, err := setAutostartEnabled(*body.Autostart)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, fmt.Sprintf("Không thể cập nhật khởi động cùng Windows: %v", err))
			return
		}
		autoRes = res
	}
	pub := s.cfg.GetPublicConfig()
	s.hub.Broadcast("config_updated", pub)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": pub, "autostart": autoRes})
}

func (s *Server) handleUpdatePin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}
	var body struct {
		Enabled bool   `json:"enabled"`
		Pin     string `json:"pin"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "Dữ liệu không hợp lệ.")
		return
	}
	if err := s.cfg.ConfigurePin(body.Enabled, body.Pin); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	pub := s.cfg.GetPublicConfig()
	s.hub.Broadcast("config_updated", pub)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": pub})
}

func (s *Server) handleFirewallSetup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}
	if !isLocalhostIP(r.RemoteAddr) {
		writeErr(w, http.StatusForbidden, "Chỉ có thể cấu hình Firewall trực tiếp trên máy tính.")
		return
	}
	if err := setupWindowsFirewall(s.port); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	res, err := s.updater.Check()
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuth(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, s.updater.Status())
}

func (s *Server) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if !s.requireAuth(w, r) {
		return
	}
	if !isLocalhostIP(r.RemoteAddr) {
		writeErr(w, http.StatusForbidden, "Hãy bấm Cập nhật PC trực tiếp trên máy tính ThinkPad.")
		return
	}
	m, err := s.updater.ApplySelfUpdate(s.onBeforeExit)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"restarting": true,
		"version":    m.Version,
	})
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	if !s.isAuthorized(r) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer func() {
		s.hub.Unregister(conn)
		_ = conn.Close()
	}()

	clientIP := parseClientIP(r.RemoteAddr)
	devName, devType := detectDeviceInfo(r.Header.Get("User-Agent"), clientIP, s.cfg.LaptopName())
	if custom := strings.TrimSpace(r.URL.Query().Get("name")); custom != "" {
		runes := []rune(custom)
		if len(runes) > 40 {
			custom = string(runes[:40])
		}
		devName = custom
	}

	s.hub.Register(conn, DeviceClient{
		ID:          randomHex(4),
		Name:        devName,
		Type:        devType,
		IP:          clientIP,
		ConnectedAt: time.Now().Unix(),
	})

	_ = conn.SetReadDeadline(time.Now().Add(70 * time.Second))
	for {
		msgType, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(70 * time.Second))
		if msgType == websocket.TextMessage && string(data) == "ping" {
			s.hub.mu.RLock()
			wm := s.hub.writeMu[conn]
			s.hub.mu.RUnlock()
			if wm != nil {
				wm.Lock()
				_ = conn.SetWriteDeadline(time.Now().Add(8 * time.Second))
				_ = conn.WriteMessage(websocket.TextMessage, []byte("pong"))
				wm.Unlock()
			}
		}
	}
}
