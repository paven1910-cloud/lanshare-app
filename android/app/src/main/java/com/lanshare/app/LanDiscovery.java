package com.lanshare.app;

import android.content.Context;
import android.net.nsd.NsdManager;
import android.net.nsd.NsdServiceInfo;
import android.net.wifi.WifiManager;

import org.json.JSONObject;

import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.net.DatagramPacket;
import java.net.DatagramSocket;
import java.net.HttpURLConnection;
import java.net.Inet4Address;
import java.net.InetAddress;
import java.net.InterfaceAddress;
import java.net.NetworkInterface;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Enumeration;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.atomic.AtomicBoolean;

/**
 * Multi-strategy zero-friction LAN discovery for Samsung Galaxy S25:
 * 1) UDP broadcast on port 8889 (finds ThinkPad even if router blocks .local mDNS)
 * 2) Android NsdManager (_lanshare._tcp.)
 * 3) Fast HTTP /api/ping on last-known IP & lanshare.local:8888
 */
public final class LanDiscovery {
    public static final int UDP_PORT = 8889;
    public static final int DEFAULT_HTTP_PORT = 8888;
    private static final String DISCOVER_MSG = "LANSHARE_DISCOVER";

    public static final class DiscoveredPC {
        public final String name;
        public final String ip;
        public final int port;
        public final String version;

        public DiscoveredPC(String name, String ip, int port, String version) {
            this.name = (name == null || name.trim().isEmpty()) ? "ThinkPad" : name.trim();
            this.ip = ip;
            this.port = port > 0 ? port : DEFAULT_HTTP_PORT;
            this.version = version == null ? "" : version;
        }

        public String baseUrl() {
            return "http://" + ip + ":" + port;
        }
    }

    public interface OnFound {
        void onFound(DiscoveredPC pc);
    }

    public interface OnFinished {
        void onFinished(List<DiscoveredPC> pcs);
    }

    private final Context context;
    private final AtomicBoolean running = new AtomicBoolean(false);

    public LanDiscovery(Context context) {
        this.context = context.getApplicationContext();
    }

    public void discover(String lastKnownUrl, OnFound onFound, OnFinished onFinished) {
        if (!running.compareAndSet(false, true)) return;

        new Thread(() -> {
            ConcurrentHashMap<String, DiscoveredPC> foundMap = new ConcurrentHashMap<>();
            AtomicBoolean firstDelivered = new AtomicBoolean(false);

            WifiManager.MulticastLock multicastLock = null;
            try {
                WifiManager wm = (WifiManager) context.getSystemService(Context.WIFI_SERVICE);
                if (wm != null) {
                    multicastLock = wm.createMulticastLock("LanShareDiscovery");
                    multicastLock.setReferenceCounted(true);
                    multicastLock.acquire();
                }
            } catch (Exception ignored) {}

            OnFound registerPC = pc -> {
                String key = pc.ip + ":" + pc.port;
                boolean existed = foundMap.putIfAbsent(key, pc) != null;
                if (!existed || firstDelivered.compareAndSet(false, true)) {
                    firstDelivered.set(true);
                    onFound.onFound(pc);
                }
            };

            // 1) Fast parallel HTTP probes (last-known URL + lanshare.local)
            Set<String> probeUrls = new LinkedHashSet<>();
            if (lastKnownUrl != null && !lastKnownUrl.trim().isEmpty()) {
                probeUrls.add(stripTrailingSlash(lastKnownUrl.trim()));
            }
            probeUrls.add("http://lanshare.local:" + DEFAULT_HTTP_PORT);

            List<Thread> probeThreads = new ArrayList<>();
            for (String base : probeUrls) {
                Thread t = new Thread(() -> {
                    DiscoveredPC pc = pingServer(base);
                    if (pc != null) registerPC.onFound(pc);
                });
                t.start();
                probeThreads.add(t);
            }

            // 2) Parallel Android NsdManager (_lanshare._tcp.)
            NsdManager nsdManager = (NsdManager) context.getSystemService(Context.NSD_SERVICE);
            NsdManager.DiscoveryListener nsdListener = null;
            if (nsdManager != null) {
                nsdListener = new NsdManager.DiscoveryListener() {
                    @Override public void onDiscoveryStarted(String regType) {}
                    @Override public void onServiceLost(NsdServiceInfo serviceInfo) {}
                    @Override public void onDiscoveryStopped(String serviceType) {}
                    @Override public void onStartDiscoveryFailed(String serviceType, int errorCode) {}
                    @Override public void onStopDiscoveryFailed(String serviceType, int errorCode) {}

                    @Override
                    public void onServiceFound(NsdServiceInfo service) {
                        try {
                            nsdManager.resolveService(service, new NsdManager.ResolveListener() {
                                @Override public void onResolveFailed(NsdServiceInfo si, int err) {}
                                @Override
                                public void onServiceResolved(NsdServiceInfo si) {
                                    InetAddress host = si.getHost();
                                    if (host == null || host.getHostAddress() == null) return;
                                    int port = si.getPort() > 0 ? si.getPort() : DEFAULT_HTTP_PORT;
                                    String ip = host.getHostAddress();
                                    DiscoveredPC verified = pingServer("http://" + ip + ":" + port);
                                    if (verified == null) {
                                        verified = new DiscoveredPC(si.getServiceName(), ip, port, "");
                                    }
                                    registerPC.onFound(verified);
                                }
                            });
                        } catch (Exception ignored) {}
                    }
                };
                try {
                    nsdManager.discoverServices("_lanshare._tcp.", NsdManager.PROTOCOL_DNS_SD, nsdListener);
                } catch (Exception e) {
                    nsdListener = null;
                }
            }

            // 3) UDP Broadcast waves on port 8889 (works across ANY Wi-Fi router)
            try (DatagramSocket socket = new DatagramSocket()) {
                socket.setBroadcast(true);
                socket.setSoTimeout(350);
                byte[] payload = DISCOVER_MSG.getBytes(StandardCharsets.UTF_8);
                List<InetAddress> targets = collectBroadcastAddresses();
                byte[] recvBuf = new byte[1024];

                for (int wave = 0; wave < 4; wave++) {
                    for (InetAddress addr : targets) {
                        try {
                            socket.send(new DatagramPacket(payload, payload.length, addr, UDP_PORT));
                        } catch (Exception ignored) {}
                    }
                    long waveEnd = System.currentTimeMillis() + 450;
                    while (System.currentTimeMillis() < waveEnd) {
                        try {
                            DatagramPacket pkt = new DatagramPacket(recvBuf, recvBuf.length);
                            socket.receive(pkt);
                            String text = new String(pkt.getData(), 0, pkt.getLength(), StandardCharsets.UTF_8);
                            JSONObject json = new JSONObject(text);
                            if ("LanShare".equals(json.optString("app"))) {
                                String ip = json.optString("ip", "");
                                if (ip.isEmpty() && pkt.getAddress() != null) {
                                    ip = pkt.getAddress().getHostAddress();
                                }
                                int port = json.optInt("port", DEFAULT_HTTP_PORT);
                                String name = json.optString("name", "ThinkPad");
                                String ver = json.optString("version", "");
                                if (ip != null && !ip.isEmpty()) {
                                    registerPC.onFound(new DiscoveredPC(name, ip, port, ver));
                                }
                            }
                        } catch (Exception ignored) {
                            // slice timeout
                        }
                    }
                    if (!foundMap.isEmpty() && wave >= 1) break;
                }
            } catch (Exception ignored) {}

            for (Thread t : probeThreads) {
                try { t.join(400); } catch (InterruptedException ignored) {}
            }
            if (nsdManager != null && nsdListener != null) {
                try { nsdManager.stopServiceDiscovery(nsdListener); } catch (Exception ignored) {}
            }
            if (multicastLock != null) {
                try { multicastLock.release(); } catch (Exception ignored) {}
            }

            running.set(false);
            onFinished.onFinished(new ArrayList<>(foundMap.values()));
        }, "lanshare-discovery").start();
    }

    private List<InetAddress> collectBroadcastAddresses() {
        Set<InetAddress> addrs = new LinkedHashSet<>();
        try {
            Enumeration<NetworkInterface> ifaces = NetworkInterface.getNetworkInterfaces();
            while (ifaces != null && ifaces.hasMoreElements()) {
                NetworkInterface iface = ifaces.nextElement();
                if (!iface.isUp() || iface.isLoopback()) continue;
                for (InterfaceAddress ia : iface.getInterfaceAddresses()) {
                    InetAddress bcast = ia.getBroadcast();
                    if (bcast instanceof Inet4Address) {
                        addrs.add(bcast);
                    }
                }
            }
        } catch (Exception ignored) {}
        try {
            addrs.add(InetAddress.getByName("255.255.255.255"));
        } catch (Exception ignored) {}
        return new ArrayList<>(addrs);
    }

    public DiscoveredPC pingServer(String baseUrl) {
        HttpURLConnection conn = null;
        try {
            String clean = stripTrailingSlash(baseUrl);
            conn = (HttpURLConnection) new URL(clean + "/api/ping").openConnection();
            conn.setConnectTimeout(1100);
            conn.setReadTimeout(1100);
            conn.setRequestMethod("GET");
            conn.setRequestProperty("User-Agent", "LanShare-Android/" + BuildConfig.VERSION_NAME);
            if (conn.getResponseCode() != 200) return null;

            StringBuilder sb = new StringBuilder();
            try (BufferedReader br = new BufferedReader(new InputStreamReader(conn.getInputStream(), StandardCharsets.UTF_8))) {
                String line;
                while ((line = br.readLine()) != null) sb.append(line);
            }
            JSONObject json = new JSONObject(sb.toString());
            if (!"LanShare".equals(json.optString("app"))) return null;

            URL parsed = new URL(clean);
            String ip = json.optString("ip", "");
            if (ip.isEmpty()) ip = parsed.getHost();
            int port = json.optInt("port", parsed.getPort() > 0 ? parsed.getPort() : DEFAULT_HTTP_PORT);
            return new DiscoveredPC(
                json.optString("name", "ThinkPad"),
                ip,
                port,
                json.optString("version", "")
            );
        } catch (Exception ignored) {
            return null;
        } finally {
            if (conn != null) conn.disconnect();
        }
    }

    private static String stripTrailingSlash(String s) {
        while (s.endsWith("/")) s = s.substring(0, s.length() - 1);
        return s;
    }
}
