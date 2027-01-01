package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/grandcat/zeroconf"
)

const DiscoveryUDPPort = 8889

func parseClientIP(remoteAddr string) string {
	host := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		host = h
	}
	if idx := strings.Index(host, "%"); idx >= 0 {
		host = host[:idx]
	}
	return strings.Trim(host, "[] ")
}

func isPrivateOrLocalIP(ipStr string) bool {
	ipStr = parseClientIP(ipStr)
	addr, err := netip.ParseAddr(ipStr)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast()
}

func isLocalhostIP(ipStr string) bool {
	ipStr = parseClientIP(ipStr)
	addr, err := netip.ParseAddr(ipStr)
	if err != nil {
		return false
	}
	return addr.Unmap().IsLoopback()
}

func scoreIPv4(ip string) int {
	if strings.HasPrefix(ip, "127.") || strings.HasPrefix(ip, "169.254.") {
		return -100
	}
	if strings.HasPrefix(ip, "192.168.56.") || strings.HasPrefix(ip, "192.168.99.") {
		return 10
	}
	if strings.HasPrefix(ip, "192.168.") {
		return 100
	}
	if strings.HasPrefix(ip, "10.") {
		return 80
	}
	if strings.HasPrefix(ip, "172.") {
		return 40
	}
	return 20
}

func getPrimaryLANIP() string {
	targets := []string{"1.1.1.1:80", "8.8.8.8:80", "192.168.1.1:80", "10.0.0.1:80"}
	for _, t := range targets {
		conn, err := net.DialTimeout("udp4", t, 200*time.Millisecond)
		if err != nil {
			continue
		}
		localAddr, ok := conn.LocalAddr().(*net.UDPAddr)
		_ = conn.Close()
		if ok && localAddr.IP != nil {
			ip := localAddr.IP.String()
			if !strings.HasPrefix(ip, "127.") && !strings.HasPrefix(ip, "169.254.") {
				return ip
			}
		}
	}
	all := getAllLANIPs()
	if len(all) > 0 {
		return all[0]
	}
	return "127.0.0.1"
}

func getAllLANIPs() []string {
	found := make(map[string]bool)
	if conn, err := net.DialTimeout("udp4", "1.1.1.1:80", 200*time.Millisecond); err == nil {
		if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP != nil {
			ip := addr.IP.String()
			if !strings.HasPrefix(ip, "127.") && !strings.HasPrefix(ip, "169.254.") {
				found[ip] = true
			}
		}
		_ = conn.Close()
	}

	ifaces, err := net.Interfaces()
	if err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			// Deprioritize obvious virtual adapters by name if possible
			lowerName := strings.ToLower(iface.Name)
			if strings.Contains(lowerName, "vethernet") || strings.Contains(lowerName, "wsl") || strings.Contains(lowerName, "virtualbox") || strings.Contains(lowerName, "vmware") {
				continue
			}
			addrs, err := iface.Addrs()
			if err != nil {
				continue
			}
			for _, a := range addrs {
				ipNet, ok := a.(*net.IPNet)
				if !ok || ipNet.IP == nil {
					continue
				}
				v4 := ipNet.IP.To4()
				if v4 == nil {
					continue
				}
				ip := v4.String()
				if isPrivateOrLocalIP(ip) && !strings.HasPrefix(ip, "127.") && !strings.HasPrefix(ip, "169.254.") {
					found[ip] = true
				}
			}
		}
	}

	out := make([]string, 0, len(found))
	for ip := range found {
		out = append(out, ip)
	}
	sort.Slice(out, func(i, j int) bool {
		si, sj := scoreIPv4(out[i]), scoreIPv4(out[j])
		if si != sj {
			return si > sj
		}
		return out[i] < out[j]
	})
	return out
}

type DiscoveryPacket struct {
	App     string `json:"app"`
	Name    string `json:"name"`
	IP      string `json:"ip"`
	Port    int    `json:"port"`
	Version string `json:"version"`
	MDNS    string `json:"mdns"`
}

// DiscoveryService handles both UDP broadcast discovery (for instant Android APK discovery
// across ANY Wi-Fi network) and mDNS (.local) with automatic Wi-Fi switch & wake-from-sleep refresh.
type DiscoveryService struct {
	mu           sync.RWMutex
	cfg          *ConfigManager
	port         int
	mdnsName     string
	httpServer   *zeroconf.Server
	lanServer    *zeroconf.Server
	udpConn      *net.UDPConn
	activeIP     string
	mdnsActive   bool
	mdnsErr      string
	stopCh       chan struct{}
	onIPChange   func(newIP string)
}

func NewDiscoveryService(cfg *ConfigManager, port int) *DiscoveryService {
	name := strings.ToLower(strings.TrimSpace(cfg.MDNSName()))
	name = strings.ReplaceAll(name, " ", "-")
	if name == "" {
		name = DefaultMDNSName
	}
	return &DiscoveryService{
		cfg:      cfg,
		port:     port,
		mdnsName: name,
		activeIP: getPrimaryLANIP(),
		stopCh:   make(chan struct{}),
	}
}

func (d *DiscoveryService) MDNSURL() string {
	return fmt.Sprintf("http://%s.local:%d", d.mdnsName, d.port)
}

func (d *DiscoveryService) MDNSStatus() (bool, string) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.mdnsActive, d.mdnsErr
}

func (d *DiscoveryService) Start(onIPChange func(newIP string)) {
	d.mu.Lock()
	d.onIPChange = onIPChange
	d.mu.Unlock()

	d.startMDNS()
	go d.runUDPResponder()
	go d.runWiFiWatcher()
}

func (d *DiscoveryService) startMDNS() bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.stopMDNSLocked()
	ip := getPrimaryLANIP()
	d.activeIP = ip
	if strings.HasPrefix(ip, "127.") {
		d.mdnsActive = false
		d.mdnsErr = "Chưa phát hiện kết nối Wi-Fi/LAN."
		return false
	}

	txt := []string{
		"app=LanShare",
		"version=" + AppVersion,
		"name=" + d.cfg.LaptopName(),
		"ip=" + ip,
	}

	s1, err1 := zeroconf.RegisterProxy(
		"LanShare ("+d.mdnsName+")",
		"_lanshare._tcp",
		"local.",
		d.port,
		d.mdnsName,
		[]string{ip},
		txt,
		nil,
	)
	s2, err2 := zeroconf.RegisterProxy(
		"LanShare ("+d.mdnsName+")",
		"_http._tcp",
		"local.",
		d.port,
		d.mdnsName,
		[]string{ip},
		txt,
		nil,
	)

	if err1 != nil && err2 != nil {
		d.mdnsActive = false
		d.mdnsErr = err1.Error()
		return false
	}
	d.lanServer = s1
	d.httpServer = s2
	d.mdnsActive = true
	d.mdnsErr = ""
	return true
}

func (d *DiscoveryService) stopMDNSLocked() {
	if d.lanServer != nil {
		d.lanServer.Shutdown()
		d.lanServer = nil
	}
	if d.httpServer != nil {
		d.httpServer.Shutdown()
		d.httpServer = nil
	}
	d.mdnsActive = false
}

func (d *DiscoveryService) RefreshIfNeeded(force bool) bool {
	curIP := getPrimaryLANIP()
	d.mu.RLock()
	ipChanged := curIP != d.activeIP
	needs := force || ipChanged || (!d.mdnsActive && !strings.HasPrefix(curIP, "127."))
	cb := d.onIPChange
	d.mu.RUnlock()

	if !needs {
		return false
	}
	ok := d.startMDNS()
	if ipChanged && cb != nil {
		cb(curIP)
	}
	return ok
}

func (d *DiscoveryService) runWiFiWatcher() {
	const interval = 5 * time.Second
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	last := time.Now()
	for {
		select {
		case <-d.stopCh:
			return
		case now := <-ticker.C:
			wokeFromSleep := now.Sub(last) > interval*3
			last = now
			d.RefreshIfNeeded(wokeFromSleep)
		}
	}
}

// runUDPResponder answers "LANSHARE_DISCOVER" broadcasts on UDP 8889 so the Android APK
// discovers ThinkPad instantaneously on ANY Wi-Fi network (even when mDNS is blocked).
func (d *DiscoveryService) runUDPResponder() {
	addr := &net.UDPAddr{IP: net.IPv4zero, Port: DiscoveryUDPPort}
	conn, err := net.ListenUDP("udp4", addr)
	if err != nil {
		return
	}
	d.mu.Lock()
	d.udpConn = conn
	d.mu.Unlock()

	buf := make([]byte, 512)
	for {
		n, remote, err := conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-d.stopCh:
				return
			default:
				continue
			}
		}
		if remote == nil || !isPrivateOrLocalIP(remote.IP.String()) {
			continue
		}
		msg := strings.TrimSpace(string(buf[:n]))
		if !strings.HasPrefix(msg, "LANSHARE_DISCOVER") {
			continue
		}
		ip := getPrimaryLANIP()
		reply := DiscoveryPacket{
			App:     AppName,
			Name:    d.cfg.LaptopName(),
			IP:      ip,
			Port:    d.port,
			Version: AppVersion,
			MDNS:    d.mdnsName + ".local",
		}
		if payload, err := json.Marshal(reply); err == nil {
			_, _ = conn.WriteToUDP(payload, remote)
		}
	}
}

func (d *DiscoveryService) Stop() {
	select {
	case <-d.stopCh:
	default:
		close(d.stopCh)
	}
	d.mu.Lock()
	d.stopMDNSLocked()
	if d.udpConn != nil {
		_ = d.udpConn.Close()
		d.udpConn = nil
	}
	d.mu.Unlock()
}
