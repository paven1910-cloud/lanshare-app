package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func isAlreadyRunning(port int) bool {
	client := &http.Client{Timeout: 600 * time.Millisecond}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/api/ping", port))
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func main() {
	portFlag := flag.Int("port", 0, "Cổng lắng nghe (mặc định 8888)")
	headless := flag.Bool("headless", false, "Chạy chế độ dòng lệnh không mở System Tray")
	silent := flag.Bool("silent", false, "Không tự mở trình duyệt khi khởi động")
	updated := flag.Bool("updated", false, "Đánh dấu vừa tự cập nhật xong")
	flag.Parse()

	CleanupOldBinary()

	cfg := NewConfigManager("")
	port := *portFlag
	if port <= 0 {
		port = cfg.Port()
	}

	// Single-instance check: if LanShare is already running, just open the browser!
	if isAlreadyRunning(port) {
		if !*silent && !*headless {
			openURL(fmt.Sprintf("http://localhost:%d", port))
		}
		fmt.Printf("%s v%s đã chạy sẵn tại http://localhost:%d\n", AppName, AppVersion, port)
		return
	}

	ln, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", port))
	if err != nil {
		fmt.Fprintf(os.Stderr, "Lỗi: Cổng %d đang bận (%v)\n", port, err)
		os.Exit(1)
	}

	disc := NewDiscoveryService(cfg, port)
	disc.Start(func(newIP string) {
		notifyTrayIPChanged(newIP)
	})

	updater := NewUpdater()
	var httpSrv *http.Server

	shutdownAll := func() {
		disc.Stop()
		if httpSrv != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = httpSrv.Shutdown(ctx)
		}
	}

	srv := NewServer(cfg, disc, updater, port, shutdownAll)
	httpSrv = &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
	}

	go func() {
		_ = httpSrv.Serve(ln)
	}()

	lanIP := getPrimaryLANIP()
	fmt.Printf("============================================================\n")
	fmt.Printf("  %s v%s đang chạy!\n", AppName, AppVersion)
	fmt.Printf("  • Laptop : http://localhost:%d\n", port)
	fmt.Printf("  • Wi-Fi  : http://%s:%d  |  %s\n", lanIP, port, disc.MDNSURL())
	fmt.Printf("  • Lưu tại: %s\n", cfg.SaveDir())
	fmt.Printf("============================================================\n")

	if !*headless && isWindowsOS() {
		if !*silent {
			go func() {
				time.Sleep(350 * time.Millisecond)
				openURL(fmt.Sprintf("http://localhost:%d", port))
			}()
		}
		_, ran := runSystemTray(
			cfg,
			disc,
			port,
			*updated,
			shutdownAll,
			func() {
				srv.hub.Broadcast("config_updated", cfg.GetPublicConfig())
			},
		)
		if ran {
			shutdownAll()
			return
		}
	}

	// Headless / Linux / macOS foreground wait
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh
	shutdownAll()
}
