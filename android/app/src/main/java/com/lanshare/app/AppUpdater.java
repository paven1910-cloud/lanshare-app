package com.lanshare.app;

import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageInstaller;
import android.net.Uri;
import android.os.Build;
import android.os.Environment;
import android.provider.Settings;

import org.json.JSONObject;

import java.io.BufferedReader;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;

/**
 * 1-click self-updater for LanShare.apk using GitHub Releases latest.json + SHA-256
 * + Android's official PackageInstaller Session API (zero FileProvider/AndroidX needed).
 */
public final class AppUpdater {

    public static final class UpdateInfo {
        public final String version;
        public final int versionCode;
        public final String changelog;
        public final String apkUrl;
        public final String apkSha256;
        public final long apkSize;

        public UpdateInfo(String version, int versionCode, String changelog, String apkUrl, String apkSha256, long apkSize) {
            this.version = version;
            this.versionCode = versionCode;
            this.changelog = changelog;
            this.apkUrl = apkUrl;
            this.apkSha256 = apkSha256;
            this.apkSize = apkSize;
        }

        public boolean hasUpdate() {
            return versionCode > BuildConfig.VERSION_CODE;
        }
    }

    public interface Progress {
        void onProgress(int pct);
    }

    private static String manifestUrl() {
        return "https://github.com/" + BuildConfig.GITHUB_REPO
            + "/releases/latest/download/latest.json?t=" + System.currentTimeMillis();
    }

    public static UpdateInfo checkLatest() throws Exception {
        HttpURLConnection conn = (HttpURLConnection) new URL(manifestUrl()).openConnection();
        conn.setConnectTimeout(10000);
        conn.setReadTimeout(12000);
        conn.setInstanceFollowRedirects(true);
        conn.setRequestProperty("User-Agent", "LanShare-Android/" + BuildConfig.VERSION_NAME);
        conn.setRequestProperty("Cache-Control", "no-cache");
        try {
            int code = conn.getResponseCode();
            if (code != 200) {
                throw new RuntimeException("Không kiểm tra được bản mới (HTTP " + code + ")");
            }
            StringBuilder sb = new StringBuilder();
            try (BufferedReader br = new BufferedReader(new InputStreamReader(conn.getInputStream(), StandardCharsets.UTF_8))) {
                String line;
                while ((line = br.readLine()) != null) sb.append(line);
            }
            JSONObject json = new JSONObject(sb.toString());
            UpdateInfo info = new UpdateInfo(
                json.optString("version", ""),
                json.optInt("android_version_code", 0),
                json.optString("changelog", ""),
                json.optString("android_url", ""),
                json.optString("android_sha256", ""),
                json.optLong("android_size", 0L)
            );
            if (info.version.isEmpty() || info.apkUrl.isEmpty()) {
                throw new RuntimeException("Tệp thông tin cập nhật chưa sẵn sàng.");
            }
            return info;
        } finally {
            conn.disconnect();
        }
    }

    public static File downloadApk(Context context, UpdateInfo info, Progress progress) throws Exception {
        File dir = context.getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS);
        if (dir == null) dir = context.getCacheDir();
        File outFile = new File(dir, "LanShare-update.apk");
        if (outFile.exists()) outFile.delete();

        HttpURLConnection conn = (HttpURLConnection) new URL(info.apkUrl).openConnection();
        conn.setConnectTimeout(15000);
        conn.setReadTimeout(60000);
        conn.setInstanceFollowRedirects(true);
        conn.setRequestProperty("User-Agent", "LanShare-Android/" + BuildConfig.VERSION_NAME);
        try {
            int code = conn.getResponseCode();
            if (code != 200) {
                throw new RuntimeException("Tải APK thất bại (HTTP " + code + ")");
            }
            long total = conn.getContentLengthLong() > 0 ? conn.getContentLengthLong() : info.apkSize;
            MessageDigest digest = MessageDigest.getInstance("SHA-256");

            try (InputStream in = conn.getInputStream(); FileOutputStream out = new FileOutputStream(outFile)) {
                byte[] buf = new byte[64 * 1024];
                long downloaded = 0;
                int lastPct = -1;
                int n;
                while ((n = in.read(buf)) > 0) {
                    out.write(buf, 0, n);
                    digest.update(buf, 0, n);
                    downloaded += n;
                    if (total > 0) {
                        int pct = (int) Math.min(100, (downloaded * 100L) / total);
                        if (pct != lastPct) {
                            lastPct = pct;
                            progress.onProgress(pct);
                        }
                    }
                }
                out.flush();
            }

            if (info.apkSha256 != null && !info.apkSha256.trim().isEmpty()) {
                byte[] hash = digest.digest();
                StringBuilder hex = new StringBuilder(hash.length * 2);
                for (byte b : hash) hex.append(String.format("%02x", b));
                if (!hex.toString().equalsIgnoreCase(info.apkSha256.trim())) {
                    outFile.delete();
                    throw new RuntimeException("Mã kiểm tra SHA-256 không khớp — hủy cài đặt.");
                }
            }
            return outFile;
        } finally {
            conn.disconnect();
        }
    }

    public static boolean canInstallPackages(Context context) {
        return context.getPackageManager().canRequestPackageInstalls();
    }

    public static void openInstallPermissionSettings(Context context) {
        Intent intent = new Intent(
            Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
            Uri.parse("package:" + context.getPackageName())
        );
        intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
        context.startActivity(intent);
    }

    /** Streams verified APK into Android PackageInstaller Session and invokes 1-tap system confirm dialog. */
    public static void installApkViaPackageInstaller(Context context, File apkFile) throws Exception {
        PackageInstaller installer = context.getPackageManager().getPackageInstaller();
        PackageInstaller.SessionParams params =
            new PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL);
        params.setAppPackageName(context.getPackageName());
        params.setSize(apkFile.length());

        int sessionId = installer.createSession(params);
        try (PackageInstaller.Session session = installer.openSession(sessionId)) {
            try (InputStream in = new FileInputStream(apkFile);
                 OutputStream out = session.openWrite("lanshare_update", 0, apkFile.length())) {
                byte[] buf = new byte[64 * 1024];
                int n;
                while ((n = in.read(buf)) > 0) {
                    out.write(buf, 0, n);
                }
                session.fsync(out);
            }

            // Explicit BroadcastReceiver intent required for FLAG_MUTABLE on Android 14+ (Samsung S25)
            Intent callback = new Intent(context, UpdateInstallReceiver.class);
            int flags = PendingIntent.FLAG_UPDATE_CURRENT;
            if (Build.VERSION.SDK_INT >= 31) {
                flags |= PendingIntent.FLAG_MUTABLE;
            }
            PendingIntent pending = PendingIntent.getBroadcast(context, sessionId, callback, flags);
            session.commit(pending.getIntentSender());
        }
    }
}
