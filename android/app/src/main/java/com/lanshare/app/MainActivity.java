package com.lanshare.app;

import android.annotation.SuppressLint;
import android.app.Activity;
import android.app.AlertDialog;
import android.app.DownloadManager;
import android.content.ClipData;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.graphics.Color;
import android.graphics.Insets;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Environment;
import android.text.InputType;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.WindowInsets;
import android.webkit.CookieManager;
import android.webkit.JavascriptInterface;
import android.webkit.URLUtil;
import android.webkit.ValueCallback;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceError;
import android.webkit.WebResourceRequest;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.Button;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.TextView;
import android.widget.Toast;

import java.io.File;
import java.net.URLDecoder;
import java.util.ArrayList;
import java.util.List;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

public final class MainActivity extends Activity {

    private static final String PREFS = "lanshare_prefs";
    private static final String KEY_LAST_URL = "last_url";
    private static final String KEY_LAST_NAME = "last_name";
    private static final int REQ_FILE_CHOOSER = 1001;
    private static final Pattern UTF8_FILENAME = Pattern.compile("filename\\*=UTF-8''([^;]+)", Pattern.CASE_INSENSITIVE);

    private LanDiscovery discovery;
    private LinearLayout rootLayout;
    private TextView pcChipBtn;
    private TextView btnRescan;
    private TextView btnUpdate;
    private LinearLayout shareBanner;
    private TextView shareStatusText;
    private ProgressBar shareProgressBar;
    private WebView webView;
    private LinearLayout connectOverlay;
    private TextView connectTitle;
    private TextView connectDesc;
    private ProgressBar connectSpinner;

    private LanDiscovery.DiscoveredPC currentPC;
    private final List<LanDiscovery.DiscoveredPC> discoveredPCs = new ArrayList<>();
    private ValueCallback<Uri[]> fileChooserCallback;
    private File pendingUpdateApk;
    private Intent pendingShareIntent;

    private int dp(int v) {
        return Math.round(v * getResources().getDisplayMetrics().density);
    }

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        discovery = new LanDiscovery(this);

        buildUI();
        configureWebView();

        Intent startIntent = getIntent();
        if (isShareIntent(startIntent)) {
            pendingShareIntent = startIntent;
        }

        startDiscovery();
        checkApkUpdate(true);
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        setIntent(intent);
        if (isShareIntent(intent)) {
            if (currentPC != null) {
                handleShareIntent(intent, currentPC);
            } else {
                pendingShareIntent = intent;
                startDiscovery();
            }
        }
    }

    @Override
    protected void onResume() {
        super.onResume();
        if (pendingUpdateApk != null && pendingUpdateApk.exists() && AppUpdater.canInstallPackages(this)) {
            File apk = pendingUpdateApk;
            pendingUpdateApk = null;
            triggerInstaller(apk);
        }
    }

    @Override
    @SuppressWarnings("deprecation")
    public void onBackPressed() {
        if (webView != null && webView.getVisibility() == View.VISIBLE && webView.canGoBack()) {
            webView.goBack();
        } else {
            super.onBackPressed();
        }
    }

    @Override
    protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        super.onActivityResult(requestCode, resultCode, data);
        if (requestCode == REQ_FILE_CHOOSER) {
            ValueCallback<Uri[]> cb = fileChooserCallback;
            fileChooserCallback = null;
            if (cb == null) return;
            if (resultCode != RESULT_OK || data == null) {
                cb.onReceiveValue(null);
                return;
            }
            List<Uri> uris = new ArrayList<>();
            ClipData clip = data.getClipData();
            if (clip != null) {
                for (int i = 0; i < clip.getItemCount(); i++) {
                    Uri u = clip.getItemAt(i).getUri();
                    if (u != null) uris.add(u);
                }
            } else if (data.getData() != null) {
                uris.add(data.getData());
            }
            cb.onReceiveValue(uris.isEmpty() ? null : uris.toArray(new Uri[0]));
        }
    }

    private static boolean isShareIntent(Intent intent) {
        if (intent == null) return false;
        String action = intent.getAction();
        return Intent.ACTION_SEND.equals(action) || Intent.ACTION_SEND_MULTIPLE.equals(action);
    }

    private GradientDrawable pillBg(int color) {
        GradientDrawable gd = new GradientDrawable();
        gd.setColor(color);
        gd.setCornerRadius(dp(18));
        return gd;
    }

    private Button makeActionBtn(String label, int bgColor, int textColor) {
        Button b = new Button(this);
        b.setText(label);
        b.setAllCaps(false);
        b.setTextColor(textColor);
        b.setTextSize(15f);
        b.setTypeface(Typeface.DEFAULT_BOLD);
        GradientDrawable gd = new GradientDrawable();
        gd.setColor(bgColor);
        gd.setCornerRadius(dp(12));
        b.setBackground(gd);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT, dp(48)
        );
        lp.bottomMargin = dp(10);
        b.setLayoutParams(lp);
        return b;
    }

    private void buildUI() {
        int bgDark = Color.parseColor("#0C1017");
        int surfaceDark = Color.parseColor("#151C27");
        int surface2 = Color.parseColor("#1D2635");
        int accent = Color.parseColor("#1A65EB");
        int textWhite = Color.parseColor("#F1F5F9");
        int textMuted = Color.parseColor("#94A3B8");

        rootLayout = new LinearLayout(this);
        rootLayout.setOrientation(LinearLayout.VERTICAL);
        rootLayout.setBackgroundColor(bgDark);
        rootLayout.setLayoutParams(new ViewGroup.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT
        ));

        // Clean edge-to-edge inset padding on Samsung S25 (Android 15/16)
        rootLayout.setOnApplyWindowInsetsListener((v, insets) -> {
            if (Build.VERSION.SDK_INT >= 30) {
                Insets bars = insets.getInsets(WindowInsets.Type.systemBars());
                v.setPadding(bars.left, bars.top, bars.right, bars.bottom);
            } else {
                v.setPadding(
                    insets.getSystemWindowInsetLeft(),
                    insets.getSystemWindowInsetTop(),
                    insets.getSystemWindowInsetRight(),
                    insets.getSystemWindowInsetBottom()
                );
            }
            return insets;
        });

        // ---- Compact Native Top Bar ----
        LinearLayout topBar = new LinearLayout(this);
        topBar.setOrientation(LinearLayout.HORIZONTAL);
        topBar.setGravity(Gravity.CENTER_VERTICAL);
        topBar.setBackgroundColor(surfaceDark);
        topBar.setPadding(dp(12), dp(8), dp(12), dp(8));

        pcChipBtn = new TextView(this);
        pcChipBtn.setText("🔍 Đang tìm ThinkPad...");
        pcChipBtn.setTextColor(textWhite);
        pcChipBtn.setTextSize(13f);
        pcChipBtn.setTypeface(Typeface.DEFAULT_BOLD);
        pcChipBtn.setBackground(pillBg(surface2));
        pcChipBtn.setPadding(dp(12), dp(7), dp(12), dp(7));
        pcChipBtn.setSingleLine(true);
        LinearLayout.LayoutParams chipLp = new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f);
        chipLp.setMarginEnd(dp(8));
        pcChipBtn.setLayoutParams(chipLp);
        pcChipBtn.setOnClickListener(v -> showDeviceSwitcherDialog());

        btnRescan = new TextView(this);
        btnRescan.setText("⟳ Quét");
        btnRescan.setTextColor(textWhite);
        btnRescan.setTextSize(12.5f);
        btnRescan.setTypeface(Typeface.DEFAULT_BOLD);
        btnRescan.setBackground(pillBg(surface2));
        btnRescan.setPadding(dp(11), dp(7), dp(11), dp(7));
        LinearLayout.LayoutParams rescanLp = new LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT
        );
        rescanLp.setMarginEnd(dp(6));
        btnRescan.setLayoutParams(rescanLp);
        btnRescan.setOnClickListener(v -> startDiscovery());

        btnUpdate = new TextView(this);
        btnUpdate.setText("↑ v" + BuildConfig.VERSION_NAME);
        btnUpdate.setTextColor(textWhite);
        btnUpdate.setTextSize(12.5f);
        btnUpdate.setTypeface(Typeface.DEFAULT_BOLD);
        btnUpdate.setBackground(pillBg(surface2));
        btnUpdate.setPadding(dp(11), dp(7), dp(11), dp(7));
        btnUpdate.setOnClickListener(v -> checkApkUpdate(false));

        topBar.addView(pcChipBtn);
        topBar.addView(btnRescan);
        topBar.addView(btnUpdate);
        rootLayout.addView(topBar);

        // ---- Share / Update Progress Banner ----
        shareBanner = new LinearLayout(this);
        shareBanner.setOrientation(LinearLayout.VERTICAL);
        shareBanner.setBackgroundColor(Color.parseColor("#162A4C"));
        shareBanner.setPadding(dp(14), dp(10), dp(14), dp(10));
        shareBanner.setVisibility(View.GONE);

        shareStatusText = new TextView(this);
        shareStatusText.setTextColor(textWhite);
        shareStatusText.setTextSize(13f);
        shareStatusText.setTypeface(Typeface.DEFAULT_BOLD);

        shareProgressBar = new ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal);
        shareProgressBar.setMax(100);
        LinearLayout.LayoutParams pbLp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, dp(8));
        pbLp.topMargin = dp(6);
        shareProgressBar.setLayoutParams(pbLp);

        shareBanner.addView(shareStatusText);
        shareBanner.addView(shareProgressBar);
        rootLayout.addView(shareBanner);

        // ---- Main Content Frame ----
        FrameLayout contentFrame = new FrameLayout(this);
        contentFrame.setLayoutParams(new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));

        webView = new WebView(this);
        webView.setLayoutParams(new FrameLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT
        ));
        webView.setBackgroundColor(bgDark);
        webView.setVisibility(View.GONE);
        contentFrame.addView(webView);

        connectOverlay = new LinearLayout(this);
        connectOverlay.setOrientation(LinearLayout.VERTICAL);
        connectOverlay.setGravity(Gravity.CENTER);
        connectOverlay.setBackgroundColor(bgDark);
        connectOverlay.setPadding(dp(28), dp(28), dp(28), dp(28));
        connectOverlay.setLayoutParams(new FrameLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT
        ));

        connectSpinner = new ProgressBar(this);
        LinearLayout.LayoutParams spLp = new LinearLayout.LayoutParams(dp(48), dp(48));
        spLp.bottomMargin = dp(16);
        connectSpinner.setLayoutParams(spLp);

        connectTitle = new TextView(this);
        connectTitle.setText("Đang tự động tìm ThinkPad trên Wi-Fi...");
        connectTitle.setTextColor(textWhite);
        connectTitle.setTextSize(18f);
        connectTitle.setTypeface(Typeface.DEFAULT_BOLD);
        connectTitle.setGravity(Gravity.CENTER);

        connectDesc = new TextView(this);
        connectDesc.setText("Hoạt động trên mọi mạng Wi-Fi (ở viện hay ở nhà) — không cần quét QR hay nhớ địa chỉ IP.");
        connectDesc.setTextColor(textMuted);
        connectDesc.setTextSize(14f);
        connectDesc.setGravity(Gravity.CENTER);
        connectDesc.setPadding(0, dp(10), 0, dp(22));

        Button btnOverlayRescan = makeActionBtn("Quét lại Wi-Fi ngay", accent, textWhite);
        btnOverlayRescan.setOnClickListener(v -> startDiscovery());

        Button btnOverlayManual = makeActionBtn("Nhập địa chỉ IP laptop thủ công", surface2, textWhite);
        btnOverlayManual.setOnClickListener(v -> showManualIpDialog());

        Button btnOverlayUpdate = makeActionBtn("Kiểm tra cập nhật App (v" + BuildConfig.VERSION_NAME + ")", surface2, textWhite);
        btnOverlayUpdate.setOnClickListener(v -> checkApkUpdate(false));

        connectOverlay.addView(connectSpinner);
        connectOverlay.addView(connectTitle);
        connectOverlay.addView(connectDesc);
        connectOverlay.addView(btnOverlayRescan);
        connectOverlay.addView(btnOverlayManual);
        connectOverlay.addView(btnOverlayUpdate);

        contentFrame.addView(connectOverlay);
        rootLayout.addView(contentFrame);
        setContentView(rootLayout);
    }

    @SuppressLint("SetJavaScriptEnabled")
    private void configureWebView() {
        CookieManager.getInstance().setAcceptCookie(true);
        CookieManager.getInstance().setAcceptThirdPartyCookies(webView, true);

        WebSettings ws = webView.getSettings();
        ws.setJavaScriptEnabled(true);
        ws.setDomStorageEnabled(true);
        ws.setDatabaseEnabled(true);
        ws.setAllowFileAccess(true);
        ws.setAllowContentAccess(true);
        ws.setMixedContentMode(WebSettings.MIXED_CONTENT_ALWAYS_ALLOW);
        ws.setCacheMode(WebSettings.LOAD_DEFAULT);
        ws.setUserAgentString(ws.getUserAgentString() + " LanShare-Android/" + BuildConfig.VERSION_NAME);

        webView.addJavascriptInterface(new Object() {
            @JavascriptInterface
            public void checkUpdate() {
                runOnUiThread(() -> checkApkUpdate(false));
            }

            @JavascriptInterface
            public void rescan() {
                runOnUiThread(() -> startDiscovery());
            }

            @JavascriptInterface
            public String getAppVersion() {
                return BuildConfig.VERSION_NAME;
            }
        }, "LanShareAndroid");

        webView.setWebChromeClient(new WebChromeClient() {
            @Override
            public boolean onShowFileChooser(WebView view, ValueCallback<Uri[]> cb, FileChooserParams params) {
                if (fileChooserCallback != null) fileChooserCallback.onReceiveValue(null);
                fileChooserCallback = cb;
                Intent intent = new Intent(Intent.ACTION_GET_CONTENT);
                intent.addCategory(Intent.CATEGORY_OPENABLE);
                intent.setType("*/*");
                intent.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true);
                try {
                    startActivityForResult(Intent.createChooser(intent, "Chọn ảnh, video hoặc tệp để gửi"), REQ_FILE_CHOOSER);
                    return true;
                } catch (Exception e) {
                    fileChooserCallback = null;
                    return false;
                }
            }
        });

        webView.setWebViewClient(new WebViewClient() {
            @Override
            public boolean shouldOverrideUrlLoading(WebView view, WebResourceRequest req) {
                String url = req.getUrl() != null ? req.getUrl().toString() : "";
                if (currentPC != null && (url.contains(currentPC.ip) || url.contains(".local:"))) {
                    return false;
                }
                if (url.startsWith("http://") || url.startsWith("https://")) {
                    startActivity(new Intent(Intent.ACTION_VIEW, Uri.parse(url)));
                    return true;
                }
                return false;
            }

            @Override
            public void onReceivedError(WebView view, WebResourceRequest req, WebResourceError error) {
                if (req != null && req.isForMainFrame()) {
                    runOnUiThread(() -> showDisconnectedOverlay(
                        "Mất kết nối với " + (currentPC != null ? currentPC.name : "ThinkPad"),
                        "Có thể bạn vừa đổi mạng Wi-Fi hoặc laptop vừa bật lại. Bấm 'Quét lại Wi-Fi ngay' để tự tìm IP mới."
                    ));
                }
            }
        });

        webView.setDownloadListener((url, userAgent, contentDisposition, mimetype, contentLength) -> {
            try {
                String filename = extractFilename(contentDisposition, url, mimetype);
                DownloadManager dm = (DownloadManager) getSystemService(Context.DOWNLOAD_SERVICE);
                DownloadManager.Request req = new DownloadManager.Request(Uri.parse(url));
                req.setMimeType(mimetype);
                req.addRequestHeader("User-Agent", userAgent);
                String cookie = CookieManager.getInstance().getCookie(url);
                if (cookie != null) req.addRequestHeader("Cookie", cookie);
                req.setTitle(filename);
                req.setDescription("Đang tải từ " + (currentPC != null ? currentPC.name : "LanShare") + "...");
                req.setNotificationVisibility(DownloadManager.Request.VISIBILITY_VISIBLE_NOTIFY_COMPLETED);
                req.setDestinationInExternalPublicDir(Environment.DIRECTORY_DOWNLOADS, "LanShare/" + filename);
                if (dm != null) dm.enqueue(req);
                Toast.makeText(this, "Đang tải về Downloads/LanShare/" + filename, Toast.LENGTH_SHORT).show();
            } catch (Exception e) {
                Toast.makeText(this, "Lỗi tải tệp: " + e.getMessage(), Toast.LENGTH_LONG).show();
            }
        });
    }

    private static String extractFilename(String contentDisposition, String url, String mimetype) {
        if (contentDisposition != null && !contentDisposition.isEmpty()) {
            Matcher m = UTF8_FILENAME.matcher(contentDisposition);
            if (m.find()) {
                try {
                    return URLDecoder.decode(m.group(1).trim(), "UTF-8");
                } catch (Exception ignored) {}
            }
        }
        return URLUtil.guessFileName(url, contentDisposition, mimetype);
    }

    private void startDiscovery() {
        discoveredPCs.clear();
        connectSpinner.setVisibility(View.VISIBLE);
        connectTitle.setText("Đang tìm ThinkPad trên Wi-Fi...");
        connectDesc.setText("Tự động quét mạng nội bộ (UDP + mDNS) — hoạt động ở cả Wi-Fi viện lẫn Wi-Fi nhà.");
        pcChipBtn.setText("🔍 Đang quét Wi-Fi...");

        SharedPreferences prefs = getSharedPreferences(PREFS, MODE_PRIVATE);
        String lastUrl = prefs.getString(KEY_LAST_URL, null);

        discovery.discover(
            lastUrl,
            pc -> runOnUiThread(() -> {
                boolean exists = false;
                for (LanDiscovery.DiscoveredPC existing : discoveredPCs) {
                    if (existing.ip.equals(pc.ip) && existing.port == pc.port) {
                        exists = true;
                        break;
                    }
                }
                if (!exists) discoveredPCs.add(pc);
                if (currentPC == null || webView.getVisibility() != View.VISIBLE) {
                    connectToPC(pc);
                }
            }),
            list -> runOnUiThread(() -> {
                if (list.isEmpty() && webView.getVisibility() != View.VISIBLE) {
                    showDisconnectedOverlay(
                        "Chưa tìm thấy ThinkPad trên Wi-Fi này",
                        "Kiểm tra nhanh:\n1) LanShare.exe đang chạy trên ThinkPad\n2) ThinkPad và S25 cùng chung 1 Wi-Fi\n3) Bấm 'Cấu hình Firewall' trong Cài đặt trên ThinkPad (nếu vừa sang Wi-Fi mới)"
                    );
                } else if (!list.isEmpty() && currentPC != null) {
                    pcChipBtn.setText("💻 " + currentPC.name + " • " + currentPC.ip);
                }
            })
        );
    }

    private void connectToPC(LanDiscovery.DiscoveredPC pc) {
        currentPC = pc;
        getSharedPreferences(PREFS, MODE_PRIVATE).edit()
            .putString(KEY_LAST_URL, pc.baseUrl())
            .putString(KEY_LAST_NAME, pc.name)
            .apply();

        pcChipBtn.setText("💻 " + pc.name + " • " + pc.ip);
        connectOverlay.setVisibility(View.GONE);
        webView.setVisibility(View.VISIBLE);
        webView.loadUrl(pc.baseUrl());

        if (pendingShareIntent != null) {
            Intent share = pendingShareIntent;
            pendingShareIntent = null;
            handleShareIntent(share, pc);
        }
    }

    private void showDisconnectedOverlay(String title, String desc) {
        connectSpinner.setVisibility(View.GONE);
        connectTitle.setText(title);
        connectDesc.setText(desc);
        connectOverlay.setVisibility(View.VISIBLE);
        webView.setVisibility(View.GONE);
        pcChipBtn.setText("⚠ Chưa kết nối");
    }

    private void handleShareIntent(Intent intent, LanDiscovery.DiscoveredPC pc) {
        String action = intent.getAction();
        String sharedText = intent.getStringExtra(Intent.EXTRA_TEXT);
        List<Uri> uris = new ArrayList<>();

        if (Intent.ACTION_SEND.equals(action)) {
            Uri single = Build.VERSION.SDK_INT >= 33
                ? intent.getParcelableExtra(Intent.EXTRA_STREAM, Uri.class)
                : intent.getParcelableExtra(Intent.EXTRA_STREAM);
            if (single != null) uris.add(single);
        } else if (Intent.ACTION_SEND_MULTIPLE.equals(action)) {
            ArrayList<Uri> multi = Build.VERSION.SDK_INT >= 33
                ? intent.getParcelableArrayListExtra(Intent.EXTRA_STREAM, Uri.class)
                : intent.getParcelableArrayListExtra(Intent.EXTRA_STREAM);
            if (multi != null) uris.addAll(multi);
        }

        if (uris.isEmpty() && sharedText != null && !sharedText.trim().isEmpty()) {
            shareBanner.setVisibility(View.VISIBLE);
            shareStatusText.setText("Đang gửi liên kết / văn bản sang " + pc.name + "...");
            shareProgressBar.setIndeterminate(true);
            new Thread(() -> {
                String err = ShareUploader.uploadText(pc.baseUrl(), sharedText.trim());
                runOnUiThread(() -> {
                    shareBanner.setVisibility(View.GONE);
                    shareProgressBar.setIndeterminate(false);
                    Toast.makeText(
                        this,
                        err == null ? "Đã gửi văn bản sang " + pc.name + "!" : err,
                        Toast.LENGTH_LONG
                    ).show();
                });
            }).start();
            return;
        }

        if (uris.isEmpty()) return;

        shareBanner.setVisibility(View.VISIBLE);
        shareProgressBar.setIndeterminate(false);
        shareProgressBar.setProgress(0);
        shareStatusText.setText("Đang chuẩn bị gửi " + uris.size() + " tệp sang " + pc.name + "...");

        new Thread(() -> {
            String err = ShareUploader.uploadUris(this, pc.baseUrl(), uris, (idx, total, name, pct) ->
                runOnUiThread(() -> {
                    shareStatusText.setText("Đang gửi (" + idx + "/" + total + "): " + name + " — " + pct + "%");
                    shareProgressBar.setProgress(pct);
                })
            );
            runOnUiThread(() -> {
                shareBanner.setVisibility(View.GONE);
                Toast.makeText(
                    this,
                    err == null ? "Đã gửi xong " + uris.size() + " tệp sang " + pc.name + "!" : err,
                    Toast.LENGTH_LONG
                ).show();
            });
        }).start();
    }

    private void showDeviceSwitcherDialog() {
        List<String> labels = new ArrayList<>();
        for (LanDiscovery.DiscoveredPC pc : discoveredPCs) {
            labels.add("💻 " + pc.name + " (" + pc.ip + ":" + pc.port + ")");
        }
        labels.add("⟳ Quét lại mạng Wi-Fi");
        labels.add("⌨ Nhập địa chỉ IP thủ công...");

        new AlertDialog.Builder(this)
            .setTitle("Chọn máy tính kết nối")
            .setItems(labels.toArray(new String[0]), (d, which) -> {
                if (which < discoveredPCs.size()) {
                    connectToPC(discoveredPCs.get(which));
                } else if (which == discoveredPCs.size()) {
                    startDiscovery();
                } else {
                    showManualIpDialog();
                }
            })
            .setNegativeButton("Đóng", null)
            .show();
    }

    private void showManualIpDialog() {
        EditText input = new EditText(this);
        input.setHint("Ví dụ: 192.168.1.50 hoặc lanshare.local");
        input.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        if (currentPC != null) input.setText(currentPC.ip);
        input.setPadding(dp(18), dp(14), dp(18), dp(14));

        new AlertDialog.Builder(this)
            .setTitle("Kết nối thủ công tới ThinkPad")
            .setView(input)
            .setPositiveButton("Kết nối", (d, w) -> {
                String raw = input.getText().toString().trim()
                    .replace("http://", "")
                    .replace("https://", "");
                while (raw.endsWith("/")) raw = raw.substring(0, raw.length() - 1);
                if (raw.isEmpty()) return;
                String[] parts = raw.split(":");
                String host = parts[0];
                int port = LanDiscovery.DEFAULT_HTTP_PORT;
                if (parts.length > 1) {
                    try { port = Integer.parseInt(parts[1]); } catch (NumberFormatException ignored) {}
                }
                connectToPC(new LanDiscovery.DiscoveredPC("ThinkPad", host, port, ""));
            })
            .setNegativeButton("Hủy", null)
            .show();
    }

    // ---- 1-Click In-App APK Auto-Update ----
    private void checkApkUpdate(boolean silent) {
        if (!silent) {
            Toast.makeText(this, "Đang kiểm tra bản cập nhật mới...", Toast.LENGTH_SHORT).show();
        }
        new Thread(() -> {
            try {
                AppUpdater.UpdateInfo info = AppUpdater.checkLatest();
                runOnUiThread(() -> {
                    if (info.hasUpdate()) {
                        btnUpdate.setText("● Cập nhật v" + info.version);
                        btnUpdate.setBackground(pillBg(Color.parseColor("#C27803")));
                        if (!silent) showUpdateConfirmDialog(info);
                    } else {
                        btnUpdate.setText("↑ v" + BuildConfig.VERSION_NAME);
                        if (!silent) {
                            new AlertDialog.Builder(this)
                                .setTitle("LanShare đã là bản mới nhất")
                                .setMessage("Phiên bản hiện tại: v" + BuildConfig.VERSION_NAME
                                    + "\nBản mới nhất trên GitHub: v" + info.version)
                                .setPositiveButton("OK", null)
                                .show();
                        }
                    }
                });
            } catch (Exception e) {
                if (!silent) {
                    runOnUiThread(() -> Toast.makeText(
                        this,
                        e.getMessage() != null ? e.getMessage() : "Không kiểm tra được cập nhật",
                        Toast.LENGTH_LONG
                    ).show());
                }
            }
        }).start();
    }

    private void showUpdateConfirmDialog(AppUpdater.UpdateInfo info) {
        StringBuilder msg = new StringBuilder();
        msg.append("Phiên bản hiện tại: v").append(BuildConfig.VERSION_NAME).append("\n");
        msg.append("Phiên bản mới: v").append(info.version).append("\n\n");
        if (info.changelog != null && !info.changelog.trim().isEmpty()) {
            msg.append("Thay đổi mới:\n").append(info.changelog).append("\n\n");
        }
        msg.append("Bấm 'Cập nhật ngay' để tải và cài đè trực tiếp (giữ nguyên toàn bộ dữ liệu).");

        new AlertDialog.Builder(this)
            .setTitle("Có bản cập nhật LanShare v" + info.version)
            .setMessage(msg.toString())
            .setPositiveButton("Cập nhật ngay", (d, w) -> downloadAndInstallApk(info))
            .setNegativeButton("Để sau", null)
            .show();
    }

    private void downloadAndInstallApk(AppUpdater.UpdateInfo info) {
        shareBanner.setVisibility(View.VISIBLE);
        shareProgressBar.setIndeterminate(false);
        shareProgressBar.setProgress(0);
        shareStatusText.setText("Đang tải LanShare v" + info.version + "...");

        new Thread(() -> {
            try {
                File apk = AppUpdater.downloadApk(this, info, pct ->
                    runOnUiThread(() -> {
                        shareStatusText.setText("Đang tải LanShare v" + info.version + "... " + pct + "%");
                        shareProgressBar.setProgress(pct);
                    })
                );
                runOnUiThread(() -> {
                    shareBanner.setVisibility(View.GONE);
                    if (!AppUpdater.canInstallPackages(this)) {
                        pendingUpdateApk = apk;
                        new AlertDialog.Builder(this)
                            .setTitle("Cấp quyền cài cập nhật (1 lần duy nhất)")
                            .setMessage("Bật 'Cho phép từ nguồn này' cho LanShare rồi bấm Quay lại — app sẽ tự mở hộp thoại Cập nhật ngay.")
                            .setPositiveButton("Mở Cài đặt", (d, w) -> AppUpdater.openInstallPermissionSettings(this))
                            .setNegativeButton("Hủy", null)
                            .show();
                    } else {
                        triggerInstaller(apk);
                    }
                });
            } catch (Exception e) {
                runOnUiThread(() -> {
                    shareBanner.setVisibility(View.GONE);
                    Toast.makeText(this, "Lỗi tải cập nhật: " + e.getMessage(), Toast.LENGTH_LONG).show();
                });
            }
        }).start();
    }

    private void triggerInstaller(File apkFile) {
        try {
            AppUpdater.installApkViaPackageInstaller(this, apkFile);
        } catch (Exception e) {
            Toast.makeText(this, "Không mở được trình cài đặt: " + e.getMessage(), Toast.LENGTH_LONG).show();
        }
    }
}
