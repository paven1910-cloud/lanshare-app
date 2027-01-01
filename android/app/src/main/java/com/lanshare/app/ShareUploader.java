package com.lanshare.app;

import android.content.Context;
import android.database.Cursor;
import android.net.Uri;
import android.os.Build;
import android.provider.OpenableColumns;
import android.webkit.CookieManager;

import org.json.JSONObject;

import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.net.URLEncoder;
import java.nio.charset.StandardCharsets;
import java.util.List;

/**
 * Streams shared photos, multi-GB 4K videos, files, and links from Samsung S25 Share Sheet
 * directly to ThinkPad with O(1) RAM chunked streaming.
 */
public final class ShareUploader {

    public interface ProgressCallback {
        void onProgress(int index, int total, String fileName, int pct);
    }

    private static String deviceDisplayName() {
        String model = Build.MODEL == null ? "" : Build.MODEL.trim();
        if (model.toUpperCase().startsWith("SM-S93")) {
            return "Samsung Galaxy S25";
        }
        if (!model.isEmpty()) {
            return "Samsung " + model;
        }
        return "Samsung Galaxy S25";
    }

    private static String encodeHeader(String s) {
        try {
            return URLEncoder.encode(s, "UTF-8").replace("+", "%20");
        } catch (Exception e) {
            return s;
        }
    }

    private static String[] resolveFileMeta(Context context, Uri uri) {
        String name = "file_" + System.currentTimeMillis();
        long size = -1L;
        try (Cursor c = context.getContentResolver().query(
                uri,
                new String[]{OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE},
                null, null, null)) {
            if (c != null && c.moveToFirst()) {
                int nIdx = c.getColumnIndex(OpenableColumns.DISPLAY_NAME);
                int sIdx = c.getColumnIndex(OpenableColumns.SIZE);
                if (nIdx >= 0) {
                    String n = c.getString(nIdx);
                    if (n != null && !n.trim().isEmpty()) name = n;
                }
                if (sIdx >= 0 && !c.isNull(sIdx)) {
                    size = c.getLong(sIdx);
                }
            }
        } catch (Exception ignored) {}
        return new String[]{name, Long.toString(size)};
    }

    public static String uploadText(String baseUrl, String text) {
        HttpURLConnection conn = null;
        try {
            String clean = baseUrl.endsWith("/") ? baseUrl.substring(0, baseUrl.length() - 1) : baseUrl;
            conn = (HttpURLConnection) new URL(clean + "/api/text").openConnection();
            conn.setConnectTimeout(8000);
            conn.setReadTimeout(15000);
            conn.setRequestMethod("POST");
            conn.setDoOutput(true);
            conn.setRequestProperty("Content-Type", "application/json; charset=utf-8");
            conn.setRequestProperty("User-Agent", "LanShare-Android/" + BuildConfig.VERSION_NAME);
            String cookie = CookieManager.getInstance().getCookie(clean);
            if (cookie != null) conn.setRequestProperty("Cookie", cookie);

            JSONObject obj = new JSONObject();
            obj.put("text", text);
            obj.put("sender_name", deviceDisplayName());
            obj.put("sender_type", "phone");
            byte[] payload = obj.toString().getBytes(StandardCharsets.UTF_8);

            try (OutputStream out = conn.getOutputStream()) {
                out.write(payload);
            }
            int code = conn.getResponseCode();
            if (code >= 200 && code < 300) return null;
            if (code == 401) return "Laptop đang bật mã PIN 4 số — hãy mở khóa trước.";
            return "Lỗi máy chủ (HTTP " + code + ")";
        } catch (Exception e) {
            return "Lỗi gửi văn bản: " + e.getMessage();
        } finally {
            if (conn != null) conn.disconnect();
        }
    }

    /** Returns null on success, or Vietnamese error message on failure. */
    public static String uploadUris(Context context, String baseUrl, List<Uri> uris, ProgressCallback cb) {
        String clean = baseUrl.endsWith("/") ? baseUrl.substring(0, baseUrl.length() - 1) : baseUrl;
        int total = uris.size();
        for (int i = 0; i < total; i++) {
            Uri uri = uris.get(i);
            String[] meta = resolveFileMeta(context, uri);
            String fileName = meta[0];
            long fileSize = Long.parseLong(meta[1]);
            cb.onProgress(i + 1, total, fileName, 0);

            HttpURLConnection conn = null;
            try (InputStream in = context.getContentResolver().openInputStream(uri)) {
                if (in == null) return "Không đọc được tệp: " + fileName;

                conn = (HttpURLConnection) new URL(clean + "/api/upload").openConnection();
                conn.setConnectTimeout(10000);
                conn.setReadTimeout(120000);
                conn.setRequestMethod("POST");
                conn.setDoOutput(true);
                conn.setChunkedStreamingMode(65536); // O(1) RAM chunked streaming!
                conn.setRequestProperty("Content-Type", "application/octet-stream");
                conn.setRequestProperty("X-File-Name", encodeHeader(fileName));
                if (fileSize > 0) conn.setRequestProperty("X-File-Size", Long.toString(fileSize));
                conn.setRequestProperty("X-Sender-Name", encodeHeader(deviceDisplayName()));
                conn.setRequestProperty("X-Sender-Type", "phone");
                conn.setRequestProperty("User-Agent", "LanShare-Android/" + BuildConfig.VERSION_NAME);
                String cookie = CookieManager.getInstance().getCookie(clean);
                if (cookie != null) conn.setRequestProperty("Cookie", cookie);

                byte[] buf = new byte[128 * 1024];
                long sent = 0;
                int lastPct = -1;
                try (OutputStream out = conn.getOutputStream()) {
                    int n;
                    while ((n = in.read(buf)) > 0) {
                        out.write(buf, 0, n);
                        sent += n;
                        if (fileSize > 0) {
                            int pct = (int) Math.min(100, (sent * 100L) / fileSize);
                            if (pct != lastPct && (pct - lastPct >= 2 || pct == 100)) {
                                lastPct = pct;
                                cb.onProgress(i + 1, total, fileName, pct);
                            }
                        }
                    }
                    out.flush();
                }

                int code = conn.getResponseCode();
                if (code == 401) return "Laptop đang bật mã PIN 4 số — hãy mở khóa trước trong app.";
                if (code < 200 || code >= 300) return "Gửi thất bại '" + fileName + "' (HTTP " + code + ")";
            } catch (Exception e) {
                return "Lỗi gửi '" + fileName + "': " + e.getMessage();
            } finally {
                if (conn != null) conn.disconnect();
            }
        }
        return null;
    }
}
