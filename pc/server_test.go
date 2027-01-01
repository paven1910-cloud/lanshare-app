package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func newTestServer(t *testing.T) (*Server, *ConfigManager, string) {
	t.Helper()
	tmp := t.TempDir()
	saveDir := filepath.Join(tmp, "saved")
	cfg := NewConfigManager(filepath.Join(tmp, "appdata"))
	if _, err := cfg.UpdateSaveDir(saveDir, true); err != nil {
		t.Fatalf("UpdateSaveDir: %v", err)
	}
	srv := NewServer(cfg, nil, NewUpdater(), 8888, nil)
	return srv, cfg, saveDir
}

func TestSanitizeFilename(t *testing.T) {
	if got := sanitizeFilename("Báo cáo tài chính 2026.pdf"); got != "Báo cáo tài chính 2026.pdf" {
		t.Fatalf("unexpected Vietnamese name: %q", got)
	}
	if got := sanitizeFilename("../../etc/passwd"); got != "passwd" {
		t.Fatalf("traversal not stripped: %q", got)
	}
	if got := sanitizeFilename(`C:\Windows\evil.exe`); got != "evil.exe" {
		t.Fatalf("windows path not stripped: %q", got)
	}
	if got := sanitizeFilename("CON.txt"); got != "_CON.txt" {
		t.Fatalf("reserved name not guarded: %q", got)
	}
}

func TestSemverCompare(t *testing.T) {
	if !isNewerVersion("2.0.1", "2.0.0") {
		t.Fatal("expected 2.0.1 > 2.0.0")
	}
	if !isNewerVersion("2.1.0", "2.0.9") {
		t.Fatal("expected 2.1.0 > 2.0.9")
	}
	if isNewerVersion("2.0.0", "2.0.0") {
		t.Fatal("expected equal versions not newer")
	}
	if isNewerVersion("1.9.9", "2.0.0") {
		t.Fatal("expected 1.9.9 < 2.0.0")
	}
}

func TestPublicIPBlocked(t *testing.T) {
	srv, _, _ := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/info", nil)
	req.RemoteAddr = "8.8.8.8:51234"
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for public IP, got %d", rec.Code)
	}
}

func TestUploadDedupDownloadThumbZip(t *testing.T) {
	srv, _, saveDir := newTestServer(t)
	handler := srv.Handler()

	// Upload PNG image with Vietnamese filename twice
	img := image.NewRGBA(image.Rect(0, 0, 640, 480))
	for y := 0; y < 480; y++ {
		for x := 0; x < 640; x++ {
			img.Set(x, y, color.RGBA{26, 101, 235, 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}

	upload := func(name string, body []byte) SharedItem {
		req := httptest.NewRequest(http.MethodPost, "/api/upload", bytes.NewReader(body))
		req.RemoteAddr = "192.168.1.42:55555"
		req.Header.Set("X-File-Name", url.PathEscape(name))
		req.Header.Set("X-Sender-Name", url.PathEscape("Samsung Galaxy S25"))
		req.Header.Set("X-Sender-Type", "phone")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("upload failed (%d): %s", rec.Code, rec.Body.String())
		}
		var out struct {
			Item SharedItem `json:"item"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Item
	}

	item1 := upload("Ảnh S25.png", pngBuf.Bytes())
	item2 := upload("Ảnh S25.png", pngBuf.Bytes())
	if item1.Name != "Ảnh S25.png" || item2.Name != "Ảnh S25 (1).png" {
		t.Fatalf("unexpected dedup names: %q, %q", item1.Name, item2.Name)
	}
	if _, err := os.Stat(filepath.Join(saveDir, item1.Name)); err != nil {
		t.Fatalf("file not saved to disk: %v", err)
	}

	// Thumbnail
	reqThumb := httptest.NewRequest(http.MethodGet, "/api/thumb/"+item1.ID, nil)
	reqThumb.RemoteAddr = "127.0.0.1:50000"
	recThumb := httptest.NewRecorder()
	handler.ServeHTTP(recThumb, reqThumb)
	if recThumb.Code != http.StatusOK || recThumb.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("thumbnail failed: status=%d ct=%s", recThumb.Code, recThumb.Header().Get("Content-Type"))
	}

	// Streaming ZIP download
	reqZip := httptest.NewRequest(http.MethodGet, "/api/download-zip?ids="+item1.ID+","+item2.ID, nil)
	reqZip.RemoteAddr = "192.168.1.42:55555"
	recZip := httptest.NewRecorder()
	handler.ServeHTTP(recZip, reqZip)
	if recZip.Code != http.StatusOK {
		t.Fatalf("zip failed: %d", recZip.Code)
	}
	zr, err := zip.NewReader(bytes.NewReader(recZip.Body.Bytes()), int64(recZip.Body.Len()))
	if err != nil {
		t.Fatalf("invalid zip: %v", err)
	}
	if len(zr.File) != 2 {
		t.Fatalf("expected 2 entries in zip, got %d", len(zr.File))
	}
}

func TestPinAuthProtection(t *testing.T) {
	srv, cfg, _ := newTestServer(t)
	if err := cfg.ConfigurePin(true, "2580"); err != nil {
		t.Fatal(err)
	}
	handler := srv.Handler()

	// Remote phone without cookie -> 401
	req1 := httptest.NewRequest(http.MethodGet, "/api/items", nil)
	req1.RemoteAddr = "192.168.1.99:50000"
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec1.Code)
	}

	// Localhost ThinkPad -> 200 (always exempt)
	reqLocal := httptest.NewRequest(http.MethodGet, "/api/items", nil)
	reqLocal.RemoteAddr = "127.0.0.1:50000"
	recLocal := httptest.NewRecorder()
	handler.ServeHTTP(recLocal, reqLocal)
	if recLocal.Code != http.StatusOK {
		t.Fatalf("expected 200 on localhost, got %d", recLocal.Code)
	}

	// Verify PIN -> sets cookie -> unlocks
	reqVerify := httptest.NewRequest(http.MethodPost, "/api/auth/verify", bytes.NewBufferString(`{"pin":"2580"}`))
	reqVerify.RemoteAddr = "192.168.1.99:50000"
	recVerify := httptest.NewRecorder()
	handler.ServeHTTP(recVerify, reqVerify)
	if recVerify.Code != http.StatusOK {
		t.Fatalf("expected 200 verify, got %d", recVerify.Code)
	}
	cookies := recVerify.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("expected auth cookie")
	}

	req2 := httptest.NewRequest(http.MethodGet, "/api/items", nil)
	req2.RemoteAddr = "192.168.1.99:50000"
	req2.AddCookie(cookies[0])
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid cookie, got %d", rec2.Code)
	}
}
