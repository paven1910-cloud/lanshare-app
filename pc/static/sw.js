// Minimal PWA Service Worker: enables Add-to-Home-Screen on Samsung S25
// without ever caching /api/* uploads, downloads, or WebSocket traffic.
// Also provides a helpful Vietnamese offline fallback page instead of Chrome's ERR_FAILED.
const CACHE_NAME = "lanshare-shell-v2";
const SHELL_ASSETS = [
  "/static/styles.css",
  "/static/app.js",
  "/static/icons/icon-192.png",
  "/static/icons/icon-512.png"
];

function buildOfflineResponse(requestUrl) {
  const url = new URL(requestUrl);
  const port = url.port || "8888";
  const isLocalhost = url.hostname === "localhost" || url.hostname === "127.0.0.1";
  const isMdns = url.hostname.endsWith(".local");
  const mdnsLink = `http://lanshare.local:${port}/`;

  const extraHint = isLocalhost
    ? "App <strong>LanShare</strong> trên laptop hiện đang tắt. Hãy mở lại <code>start.bat</code> (hoặc <code>LanShare.exe</code>) trên ThinkPad rồi bấm Thử lại."
    : !isMdns
      ? `Bạn đang mở bằng IP cũ (<code>${url.host}</code>) của mạng Wi-Fi trước đó. Khi đổi sang Wi-Fi mới, IP của laptop đã thay đổi.`
      : "Hãy kiểm tra: (1) LanShare đang chạy trên ThinkPad, (2) Điện thoại và ThinkPad cùng 1 mạng Wi-Fi, (3) Wi-Fi trên ThinkPad đang đặt là <strong>Private network</strong>.";

  const switchBtn = (!isLocalhost && !isMdns)
    ? `<a class="btn primary" href="${mdnsLink}">Mở bằng địa chỉ cố định lanshare.local:${port}</a>`
    : "";

  const html = `<!doctype html>
<html lang="vi">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width,initial-scale=1">
  <meta name="color-scheme" content="light dark">
  <title>LanShare — Chưa kết nối được</title>
  <style>
    :root { color-scheme: light dark; }
    body {
      margin: 0; min-height: 100dvh; display: grid; place-items: center; padding: 20px;
      font-family: "Segoe UI", system-ui, Roboto, sans-serif;
      background: #0c1017; color: #f1f5f9;
    }
    @media (prefers-color-scheme: light) {
      body { background: #f4f6fa; color: #0f172a; }
      .card { background: #ffffff !important; border-color: #dce3ee !important; }
      .muted { color: #526075 !important; }
    }
    .card {
      max-width: 440px; width: 100%; background: #151c27; border: 1px solid #273347;
      border-radius: 18px; padding: 24px; text-align: center; box-sizing: border-box;
    }
    h1 { margin: 0 0 10px; font-size: 1.2rem; }
    p { margin: 0 0 16px; line-height: 1.55; font-size: 0.94rem; }
    .muted { color: #94a3b8; }
    code { background: rgba(79,149,255,0.16); padding: 2px 6px; border-radius: 6px; }
    .actions { display: flex; flex-direction: column; gap: 10px; margin-top: 18px; }
    .btn {
      display: block; padding: 12px 16px; border-radius: 12px; font-weight: 600;
      text-decoration: none; border: 1px solid #273347; background: #1d2635; color: inherit; cursor: pointer;
      font-size: 0.95rem;
    }
    .btn.primary { background: #1a65eb; border-color: #1a65eb; color: #fff; }
  </style>
</head>
<body>
  <div class="card">
    <h1>Chưa kết nối được với LanShare</h1>
    <p class="muted">${extraHint}</p>
    <div class="actions">
      ${switchBtn}
      <button class="btn ${switchBtn ? "" : "primary"}" onclick="location.reload()">Thử kết nối lại</button>
    </div>
  </div>
</body>
</html>`;

  return new Response(html, {
    status: 503,
    headers: { "Content-Type": "text/html; charset=utf-8", "Cache-Control": "no-store" }
  });
}

self.addEventListener("install", (event) => {
  event.waitUntil(
    caches.open(CACHE_NAME).then((cache) => cache.addAll(SHELL_ASSETS)).catch(() => {})
  );
  self.skipWaiting();
});

self.addEventListener("activate", (event) => {
  event.waitUntil(
    caches.keys().then((keys) =>
      Promise.all(keys.filter((k) => k !== CACHE_NAME).map((k) => caches.delete(k)))
    )
  );
  self.clients.claim();
});

self.addEventListener("fetch", (event) => {
  const url = new URL(event.request.url);
  // Never intercept non-GET requests or API endpoints
  if (event.request.method !== "GET" || url.pathname.startsWith("/api/") || url.pathname.startsWith("/ws")) {
    return;
  }

  event.respondWith(
    fetch(event.request)
      .then((res) => {
        if (res.ok && url.pathname.startsWith("/static/")) {
          const clone = res.clone();
          caches.open(CACHE_NAME).then((c) => c.put(event.request, clone)).catch(() => {});
        }
        return res;
      })
      .catch(async () => {
        const cached = await caches.match(event.request);
        if (cached) return cached;
        if (event.request.mode === "navigate") {
          return buildOfflineResponse(event.request.url);
        }
        return new Response("Offline", { status: 503 });
      })
  );
});
