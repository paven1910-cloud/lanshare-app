/* LanShare Client — Zero-dependency streaming transfers, auto-reconnect WS, PWA, PIN & folder browser */
(() => {
  "use strict";

  const state = {
    info: null,
    items: [],
    filter: "all",
    selectMode: false,
    selectedIds: new Set(),
    qrMode: "mdns",
    ws: null,
    wsRetryMs: 800,
    wsReconnectTimer: null,
    wsPingTimer: null,
    fbPath: "",
    fbParent: null,
    pinBuffer: "",
    dragCounter: 0,
    activeUploads: 0,
  };

  // ---- DOM helpers ----
  const $ = (id) => document.getElementById(id);
  const el = {
    connStatus: $("connStatus"),
    connLabel: $("connLabel"),
    currentSaveDir: $("currentSaveDir"),
    subfolderBadge: $("subfolderBadge"),
    btnQuickChangeDir: $("btnQuickChangeDir"),
    btnQuickOpenDir: $("btnQuickOpenDir"),
    dropzone: $("dropzone"),
    fileInput: $("fileInput"),
    windowDropOverlay: $("windowDropOverlay"),
    textForm: $("textForm"),
    textInput: $("textInput"),
    uploadQueue: $("uploadQueue"),
    devicesBar: $("devicesBar"),
    devicesList: $("devicesList"),
    itemsList: $("itemsList"),
    emptyState: $("emptyState"),
    countAll: $("countAll"),
    countFile: $("countFile"),
    countText: $("countText"),
    btnToggleSelect: $("btnToggleSelect"),
    btnDownloadZip: $("btnDownloadZip"),
    zipBtnLabel: $("zipBtnLabel"),
    btnOpenClear: $("btnOpenClear"),
    btnOpenUpdate: $("btnOpenUpdate"),
    updateDot: $("updateDot"),
    updateBanner: $("updateBanner"),
    updateBannerTitle: $("updateBannerTitle"),
    updateBannerSub: $("updateBannerSub"),
    btnBannerUpdate: $("btnBannerUpdate"),
    btnOpenQr: $("btnOpenQr"),
    btnOpenSettings: $("btnOpenSettings"),
    // Update dialog
    updateDialog: $("updateDialog"),
    verCurrent: $("verCurrent"),
    verLatest: $("verLatest"),
    updateStatusMsg: $("updateStatusMsg"),
    updateChangelogBox: $("updateChangelogBox"),
    updateChangelogText: $("updateChangelogText"),
    updateProgressWrap: $("updateProgressWrap"),
    updateProgressFill: $("updateProgressFill"),
    updateProgressLabel: $("updateProgressLabel"),
    btnCheckUpdateNow: $("btnCheckUpdateNow"),
    btnApplyPcUpdate: $("btnApplyPcUpdate"),
    btnTriggerAndroidUpdate: $("btnTriggerAndroidUpdate"),
    linkDownloadApk: $("linkDownloadApk"),
    // QR dialog
    qrDialog: $("qrDialog"),
    btnQrMdns: $("btnQrMdns"),
    btnQrIp: $("btnQrIp"),
    qrImage: $("qrImage"),
    qrUrlText: $("qrUrlText"),
    btnCopyQrUrl: $("btnCopyQrUrl"),
    qrHint: $("qrHint"),
    altUrlsWrap: $("altUrlsWrap"),
    altUrlsList: $("altUrlsList"),
    // Settings dialog
    settingsDialog: $("settingsDialog"),
    settingsVerBadge: $("settingsVerBadge"),
    inputSaveDir: $("inputSaveDir"),
    saveDirStatus: $("saveDirStatus"),
    btnApplySaveDir: $("btnApplySaveDir"),
    btnPickNative: $("btnPickNative"),
    btnToggleBrowser: $("btnToggleBrowser"),
    btnOpenFolderModal: $("btnOpenFolderModal"),
    presetsWrap: $("presetsWrap"),
    folderBrowser: $("folderBrowser"),
    btnFbUp: $("btnFbUp"),
    fbCurrentPath: $("fbCurrentPath"),
    btnFbChooseCurrent: $("btnFbChooseCurrent"),
    inputNewFolder: $("inputNewFolder"),
    btnFbMkdir: $("btnFbMkdir"),
    fbList: $("fbList"),
    chkSubfolderDate: $("chkSubfolderDate"),
    autostartRow: $("autostartRow"),
    chkAutostart: $("chkAutostart"),
    firewallRow: $("firewallRow"),
    btnSetupFirewall: $("btnSetupFirewall"),
    inputDeviceNick: $("inputDeviceNick"),
    btnSaveDeviceNick: $("btnSaveDeviceNick"),
    chkPinEnabled: $("chkPinEnabled"),
    pinConfigBox: $("pinConfigBox"),
    inputNewPin: $("inputNewPin"),
    btnSavePin: $("btnSavePin"),
    pinConfigStatus: $("pinConfigStatus"),
    systemThemeHint: $("systemThemeHint"),
    // Clear dialog
    clearDialog: $("clearDialog"),
    chkDeleteFilesDisk: $("chkDeleteFilesDisk"),
    // PIN unlock dialog
    pinDialog: $("pinDialog"),
    pinDots: $("pinDots"),
    pinErrorMsg: $("pinErrorMsg"),
    // Toasts & SR
    toastRegion: $("toastRegion"),
    srAnnouncer: $("srAnnouncer"),
  };

  // ---- Utilities ----
  function formatBytes(bytes) {
    if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
    const units = ["B", "KB", "MB", "GB", "TB"];
    const i = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
    const val = bytes / Math.pow(1024, i);
    return `${val >= 100 || i === 0 ? val.toFixed(0) : val.toFixed(1)} ${units[i]}`;
  }

  function formatRelativeTime(unixSec) {
    const diff = Math.max(0, Math.floor(Date.now() / 1000) - unixSec);
    if (diff < 10) return "Vừa xong";
    if (diff < 60) return `${diff} giây trước`;
    if (diff < 3600) return `${Math.floor(diff / 60)} phút trước`;
    if (diff < 86400) return `${Math.floor(diff / 3600)} giờ trước`;
    const d = new Date(unixSec * 1000);
    return d.toLocaleDateString("vi-VN") + " " + d.toLocaleTimeString("vi-VN", { hour: "2-digit", minute: "2-digit" });
  }

  function fileBadgeLabel(name) {
    const idx = name.lastIndexOf(".");
    if (idx <= 0 || idx === name.length - 1) return "FILE";
    return name.slice(idx + 1).slice(0, 4).toUpperCase();
  }

  function getSavedDeviceNick() {
    try {
      return localStorage.getItem("lanshare_device_name") || "";
    } catch (_) {
      return "";
    }
  }

  function getCurrentSenderInfo() {
    const custom = getSavedDeviceNick().trim();
    const detected = state.info?.client_device || { name: "Thiết bị", type: "other" };
    return {
      name: custom || detected.name,
      type: detected.type,
    };
  }

  // Reliable clipboard copy that works on HTTP LAN (Samsung S25) as well as localhost
  async function copyTextSafe(text) {
    if (navigator.clipboard && window.isSecureContext) {
      try {
        await navigator.clipboard.writeText(text);
        return true;
      } catch (_) {}
    }
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.setAttribute("readonly", "");
    ta.style.position = "fixed";
    ta.style.top = "-9999px";
    ta.style.left = "-9999px";
    document.body.appendChild(ta);
    ta.focus();
    ta.select();
    let ok = false;
    try {
      ok = document.execCommand("copy");
    } catch (_) {
      ok = false;
    }
    document.body.removeChild(ta);
    return ok;
  }

  function announceSR(message) {
    if (typeof document.ariaNotify === "function") {
      try {
        document.ariaNotify(message);
        return;
      } catch (_) {}
    }
    el.srAnnouncer.textContent = "";
    requestAnimationFrame(() => {
      el.srAnnouncer.textContent = message;
    });
  }

  // ---- Native Popover Toasts ----
  function showToast(message, tone = "info", durationMs = 3600) {
    // Suppress toasts while a modal dialog is open so they aren't trapped behind inert backdrop
    if (document.querySelector("dialog[open]")) {
      announceSR(message);
      return;
    }

    const supportsPopover = Object.hasOwn(HTMLElement.prototype, "popover");
    const toast = document.createElement("div");
    const toastId = `toast-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`;
    toast.id = toastId;
    toast.className = `toast toast-${tone}`;
    if (supportsPopover) {
      toast.setAttribute("popover", "manual");
    }

    const msgSpan = document.createElement("span");
    msgSpan.textContent = message;

    const closeBtn = document.createElement("button");
    closeBtn.type = "button";
    closeBtn.className = "icon-btn";
    closeBtn.setAttribute("aria-label", "Đóng thông báo");
    closeBtn.textContent = "✕";
    if (supportsPopover) {
      closeBtn.setAttribute("popovertarget", toastId);
      closeBtn.setAttribute("popovertargetaction", "hide");
    }

    toast.append(msgSpan, closeBtn);
    el.toastRegion.appendChild(toast);

    // Stack existing open toasts neatly upward
    const repositionToasts = () => {
      const openToasts = [...el.toastRegion.querySelectorAll(".toast")];
      let offset = 16;
      for (let i = openToasts.length - 1; i >= 0; i--) {
        const node = openToasts[i];
        node.style.bottom = `${offset}px`;
        offset += (node.offsetHeight || 48) + 8;
      }
    };

    const removeToast = () => {
      if (supportsPopover && toast.matches(":popover-open")) {
        try { toast.hidePopover(); } catch (_) {}
      }
      toast.remove();
      repositionToasts();
    };

    closeBtn.addEventListener("click", removeToast);

    if (supportsPopover) {
      toast.showPopover();
    } else {
      toast.classList.add("toast-fallback-open");
    }
    repositionToasts();
    announceSR(message);

    let timer = null;
    const scheduleClose = () => {
      clearTimeout(timer);
      timer = setTimeout(() => {
        if (toast.contains(document.activeElement)) {
          scheduleClose();
          return;
        }
        removeToast();
      }, durationMs);
    };
    scheduleClose();
  }

  // ---- Dialog light-dismiss fallback for browsers without `closedby` ----
  function installDialogLightDismissFallback() {
    if ("closedBy" in HTMLDialogElement.prototype) return;
    const outside = (e, dialog) => {
      const r = dialog.getBoundingClientRect();
      return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom;
    };
    for (const dialog of document.querySelectorAll('dialog[closedby="any"]')) {
      let pressedOutside = false;
      dialog.addEventListener("pointerdown", (e) => {
        pressedOutside = outside(e, dialog);
      });
      dialog.addEventListener("pointerup", (e) => {
        if (pressedOutside && outside(e, dialog)) dialog.close();
      });
    }
  }

  // ---- Theme (System / Light / Dark) ----
  const colorSchemeMeta = document.querySelector('meta[name="color-scheme"]');
  const darkMql = window.matchMedia("(prefers-color-scheme: dark)");

  function getStoredTheme() {
    try {
      const val = localStorage.getItem("color-scheme");
      return val === "light" || val === "dark" ? val : "system";
    } catch (_) {
      return "system";
    }
  }

  function applyTheme(choice, persist = true) {
    const metaVal = choice === "light" || choice === "dark" ? choice : "light dark";
    colorSchemeMeta.content = metaVal;
    if (persist) {
      try {
        if (choice === "system") localStorage.removeItem("color-scheme");
        else localStorage.setItem("color-scheme", choice);
      } catch (_) {}
    }
    updateThemeUI();
  }

  function updateThemeUI() {
    const current = getStoredTheme();
    if (el.systemThemeHint) {
      el.systemThemeHint.textContent = darkMql.matches ? "(Đang tối)" : "(Đang sáng)";
    }
    for (const btn of document.querySelectorAll(".theme-opt")) {
      btn.setAttribute("aria-checked", String(btn.dataset.theme === current));
    }
  }

  darkMql.addEventListener("change", updateThemeUI);
  window.addEventListener("storage", (e) => {
    if (e.key === "color-scheme") {
      applyTheme(getStoredTheme(), false);
    }
  });

  // ---- API Wrapper ----
  async function api(url, options = {}) {
    const res = await fetch(url, {
      credentials: "same-origin",
      ...options,
      headers: {
        ...(options.body && typeof options.body === "string" ? { "Content-Type": "application/json" } : {}),
        ...(options.headers || {}),
      },
    });
    if (res.status === 401 && url !== "/api/auth/verify") {
      openPinUnlock();
      throw new Error("Cần nhập mã PIN 4 số.");
    }
    const contentType = res.headers.get("content-type") || "";
    const data = contentType.includes("application/json") ? await res.json() : null;
    if (!res.ok) {
      throw new Error(data?.detail || `Lỗi máy chủ (${res.status})`);
    }
    return data;
  }

  // ---- PIN Unlock Flow ----
  function renderPinDots() {
    const dots = el.pinDots.querySelectorAll(".pin-dot");
    dots.forEach((dot, idx) => {
      dot.classList.toggle("filled", idx < state.pinBuffer.length);
    });
  }

  function openPinUnlock() {
    state.pinBuffer = "";
    el.pinErrorMsg.textContent = "";
    renderPinDots();
    if (!el.pinDialog.open) {
      el.pinDialog.showModal();
    }
  }

  async function submitPinBuffer() {
    if (state.pinBuffer.length !== 4) return;
    const pin = state.pinBuffer;
    el.pinErrorMsg.textContent = "Đang kiểm tra...";
    try {
      await api("/api/auth/verify", {
        method: "POST",
        body: JSON.stringify({ pin }),
      });
      el.pinDialog.close();
      state.pinBuffer = "";
      await bootstrapApp();
      showToast("Đã mở khóa kết nối thành công!", "success");
    } catch (err) {
      state.pinBuffer = "";
      renderPinDots();
      el.pinErrorMsg.textContent = err.message || "Mã PIN không đúng.";
    }
  }

  function handlePinKey(key) {
    if (!el.pinDialog.open) return;
    el.pinErrorMsg.textContent = "";
    if (key === "clear") {
      state.pinBuffer = "";
    } else if (key === "back") {
      state.pinBuffer = state.pinBuffer.slice(0, -1);
    } else if (/^\d$/.test(key) && state.pinBuffer.length < 4) {
      state.pinBuffer += key;
    }
    renderPinDots();
    if (state.pinBuffer.length === 4) {
      submitPinBuffer();
    }
  }

  // ---- Streaming File Upload (O(1) RAM, real-time MB/s, abortable) ----
  function uploadSingleFile(file) {
    return new Promise((resolve) => {
      el.uploadQueue.hidden = false;
      state.activeUploads += 1;

      const row = document.createElement("div");
      row.className = "upload-row";

      const top = document.createElement("div");
      top.className = "upload-row-top";

      const nameEl = document.createElement("span");
      nameEl.className = "upload-name";
      nameEl.textContent = file.name;

      const cancelBtn = document.createElement("button");
      cancelBtn.type = "button";
      cancelBtn.className = "btn btn-sm btn-ghost btn-danger-text";
      cancelBtn.textContent = "Hủy";

      top.append(nameEl, cancelBtn);

      const track = document.createElement("div");
      track.className = "progress-track";
      const fill = document.createElement("div");
      fill.className = "progress-fill";
      track.appendChild(fill);

      const meta = document.createElement("div");
      meta.className = "upload-meta";
      const leftMeta = document.createElement("span");
      leftMeta.textContent = `0% • 0 B / ${formatBytes(file.size)}`;
      const rightMeta = document.createElement("span");
      rightMeta.textContent = "Đang chuẩn bị...";
      meta.append(leftMeta, rightMeta);

      row.append(top, track, meta);
      el.uploadQueue.prepend(row);

      const xhr = new XMLHttpRequest();
      const sender = getCurrentSenderInfo();
      const started = performance.now();
      let lastTime = started;
      let lastLoaded = 0;

      const finishCleanup = (delayMs = 1200) => {
        state.activeUploads = Math.max(0, state.activeUploads - 1);
        setTimeout(() => {
          row.remove();
          if (el.uploadQueue.children.length === 0) {
            el.uploadQueue.hidden = true;
          }
        }, delayMs);
      };

      cancelBtn.addEventListener("click", () => {
        xhr.abort();
      });

      xhr.upload.addEventListener("progress", (evt) => {
        if (!evt.lengthComputable) return;
        const now = performance.now();
        const pct = Math.min(100, Math.round((evt.loaded / evt.total) * 100));
        fill.style.width = `${pct}%`;

        const dtSec = Math.max((now - lastTime) / 1000, 0.001);
        const totalSec = Math.max((now - started) / 1000, 0.001);
        const instSpeed = dtSec >= 0.25 ? (evt.loaded - lastLoaded) / dtSec : evt.loaded / totalSec;
        if (dtSec >= 0.25) {
          lastTime = now;
          lastLoaded = evt.loaded;
        }
        const avgSpeed = evt.loaded / totalSec;
        const speed = Number.isFinite(instSpeed) && instSpeed > 0 ? instSpeed : avgSpeed;

        leftMeta.textContent = `${pct}% • ${formatBytes(evt.loaded)} / ${formatBytes(evt.total)}`;
        rightMeta.textContent = `${formatBytes(speed)}/s`;
      });

      xhr.addEventListener("load", () => {
        if (xhr.status >= 200 && xhr.status < 300) {
          fill.style.width = "100%";
          cancelBtn.remove();
          const totalSec = Math.max((performance.now() - started) / 1000, 0.001);
          leftMeta.textContent = `Hoàn tất • ${formatBytes(file.size)}`;
          rightMeta.textContent = `${formatBytes(file.size / totalSec)}/s`;
          try {
            const parsed = JSON.parse(xhr.responseText);
            if (parsed?.item) upsertItem(parsed.item);
          } catch (_) {}
          finishCleanup(1000);
          resolve(true);
        } else if (xhr.status === 401) {
          row.remove();
          openPinUnlock();
          resolve(false);
        } else {
          let errMsg = `Lỗi (${xhr.status})`;
          try {
            errMsg = JSON.parse(xhr.responseText)?.detail || errMsg;
          } catch (_) {}
          rightMeta.textContent = errMsg;
          fill.style.background = "var(--danger)";
          cancelBtn.textContent = "Đóng";
          showToast(`Không gửi được "${file.name}": ${errMsg}`, "error");
          finishCleanup(4000);
          resolve(false);
        }
      });

      xhr.addEventListener("abort", () => {
        rightMeta.textContent = "Đã hủy";
        showToast(`Đã hủy gửi "${file.name}"`, "info", 2200);
        finishCleanup(800);
        resolve(false);
      });

      xhr.addEventListener("error", () => {
        rightMeta.textContent = "Mất kết nối mạng";
        fill.style.background = "var(--danger)";
        showToast(`Lỗi mạng khi gửi "${file.name}"`, "error");
        finishCleanup(4000);
        resolve(false);
      });

      xhr.open("POST", "/api/upload", true);
      xhr.withCredentials = true;
      xhr.setRequestHeader("Content-Type", "application/octet-stream");
      xhr.setRequestHeader("X-File-Name", encodeURIComponent(file.name));
      xhr.setRequestHeader("X-File-Size", String(file.size));
      xhr.setRequestHeader("X-Sender-Name", encodeURIComponent(sender.name));
      xhr.setRequestHeader("X-Sender-Type", sender.type);
      xhr.send(file);
    });
  }

  async function uploadFilesBatch(fileList) {
    const files = Array.from(fileList || []).filter((f) => f && f.name);
    if (!files.length) return;

    // Upload up to 2 files concurrently for max Wi-Fi throughput without choking mobile RAM
    let successCount = 0;
    const queue = [...files];
    const workers = Array.from({ length: Math.min(2, queue.length) }, async () => {
      while (queue.length) {
        const next = queue.shift();
        if (next) {
          const ok = await uploadSingleFile(next);
          if (ok) successCount += 1;
        }
      }
    });
    await Promise.all(workers);

    if (successCount > 0) {
      showToast(
        successCount === 1
          ? "Đã gửi & lưu xong 1 tệp!"
          : `Đã gửi & lưu xong ${successCount} tệp!`,
        "success"
      );
    }
  }

  // ---- Items Rendering ----
  function upsertItem(item) {
    const idx = state.items.findIndex((it) => it.id === item.id);
    if (idx >= 0) {
      state.items[idx] = item;
    } else {
      state.items.unshift(item);
    }
    renderFeed();
  }

  function removeItemLocal(id) {
    state.items = state.items.filter((it) => it.id !== id);
    state.selectedIds.delete(id);
    renderFeed();
  }

  function updateZipButton() {
    const existingFiles = state.items.filter((it) => it.kind === "file" && it.exists !== false);
    if (existingFiles.length < 2 && state.selectedIds.size === 0) {
      el.btnDownloadZip.hidden = true;
      el.btnToggleSelect.hidden = existingFiles.length < 2;
      return;
    }

    el.btnToggleSelect.hidden = false;
    el.btnToggleSelect.textContent = state.selectMode ? "Xong" : "Chọn nhiều";

    if (state.selectMode && state.selectedIds.size > 0) {
      const idsParam = encodeURIComponent([...state.selectedIds].join(","));
      el.btnDownloadZip.href = `/api/download-zip?ids=${idsParam}`;
      el.zipBtnLabel.textContent = `Tải ${state.selectedIds.size} tệp (.zip)`;
      el.btnDownloadZip.hidden = false;
    } else if (existingFiles.length >= 2) {
      el.btnDownloadZip.href = "/api/download-zip?ids=all";
      el.zipBtnLabel.textContent = `Tải tất cả (${existingFiles.length}) (.zip)`;
      el.btnDownloadZip.hidden = false;
    } else {
      el.btnDownloadZip.hidden = true;
    }
  }

  function renderFeed() {
    const allCount = state.items.length;
    const fileCount = state.items.filter((i) => i.kind === "file").length;
    const textCount = state.items.filter((i) => i.kind === "text").length;

    el.countAll.textContent = String(allCount);
    el.countFile.textContent = String(fileCount);
    el.countText.textContent = String(textCount);
    el.btnOpenClear.hidden = allCount === 0;
    updateZipButton();

    const visible = state.items.filter((i) => state.filter === "all" || i.kind === state.filter);
    el.itemsList.textContent = "";

    if (visible.length === 0) {
      el.emptyState.hidden = false;
      return;
    }
    el.emptyState.hidden = true;

    const isLaptopHost = Boolean(state.info?.is_localhost);
    const frag = document.createDocumentFragment();

    for (const item of visible) {
      const card = document.createElement("article");
      card.className = "item-card";
      if (state.selectedIds.has(item.id)) card.classList.add("is-selected");

      // Multi-select checkbox (for files)
      if (state.selectMode && item.kind === "file" && item.exists !== false) {
        const cb = document.createElement("input");
        cb.type = "checkbox";
        cb.className = "item-check";
        cb.checked = state.selectedIds.has(item.id);
        cb.setAttribute("aria-label", `Chọn ${item.name}`);
        cb.addEventListener("change", () => {
          if (cb.checked) state.selectedIds.add(item.id);
          else state.selectedIds.delete(item.id);
          card.classList.toggle("is-selected", cb.checked);
          updateZipButton();
        });
        card.appendChild(cb);
      }

      // Thumbnail / badge
      const thumb = document.createElement("div");
      thumb.className = `item-thumb${item.kind === "text" ? " is-text" : ""}`;
      if (item.kind === "file" && item.is_image && item.exists !== false) {
        const img = document.createElement("img");
        img.src = `/api/thumb/${encodeURIComponent(item.id)}`;
        img.alt = "";
        img.loading = "lazy";
        img.onerror = () => {
          thumb.textContent = fileBadgeLabel(item.name);
        };
        thumb.appendChild(img);
      } else if (item.kind === "text") {
        thumb.textContent = item.is_url ? "LINK" : "TEXT";
      } else {
        thumb.textContent = fileBadgeLabel(item.name);
      }
      card.appendChild(thumb);

      // Content block
      const main = document.createElement("div");
      main.className = "item-main";

      if (item.kind === "file") {
        const title = document.createElement("div");
        title.className = "item-title";
        title.textContent = item.name;
        main.appendChild(title);
      } else {
        const p = document.createElement("p");
        p.className = "item-text-preview";
        if (item.is_url) {
          const a = document.createElement("a");
          a.href = item.text;
          a.target = "_blank";
          a.rel = "noopener noreferrer";
          a.className = "item-link";
          a.textContent = item.text;
          p.appendChild(a);
        } else {
          p.textContent = item.text;
        }
        main.appendChild(p);
      }

      const meta = document.createElement("div");
      meta.className = "item-meta";

      const senderBadge = document.createElement("span");
      senderBadge.className = "meta-pill";
      const senderPrefix = item.sender_type === "phone" ? "📱" : item.sender_type === "laptop" ? "💻" : "📡";
      senderBadge.textContent = `${senderPrefix} ${item.sender_name || "Thiết bị"}`;
      meta.appendChild(senderBadge);

      if (item.kind === "file") {
        const sizeEl = document.createElement("span");
        sizeEl.textContent = formatBytes(item.size);
        meta.appendChild(sizeEl);

        const statusEl = document.createElement("span");
        if (item.exists === false) {
          statusEl.className = "meta-missing";
          statusEl.textContent = "File đã bị di chuyển/xóa";
        } else {
          statusEl.className = "meta-saved";
          statusEl.textContent = "Đã lưu trên laptop";
        }
        meta.appendChild(statusEl);
      }

      const timeEl = document.createElement("span");
      timeEl.textContent = formatRelativeTime(item.created_at);
      meta.appendChild(timeEl);

      main.appendChild(meta);
      card.appendChild(main);

      // Action buttons
      const actions = document.createElement("div");
      actions.className = "item-actions";

      if (item.kind === "file") {
        if (item.exists !== false) {
          const dlLink = document.createElement("a");
          dlLink.href = `/api/download/${encodeURIComponent(item.id)}`;
          dlLink.className = "btn btn-sm btn-primary";
          dlLink.setAttribute("download", item.name);
          dlLink.textContent = "Tải về";
          actions.appendChild(dlLink);

          if (isLaptopHost) {
            const openBtn = document.createElement("button");
            openBtn.type = "button";
            openBtn.className = "btn btn-sm btn-secondary";
            openBtn.textContent = "Mở thư mục";
            openBtn.addEventListener("click", () => openHostFolder(item.id));
            actions.appendChild(openBtn);
          }
        }
      } else {
        const copyBtn = document.createElement("button");
        copyBtn.type = "button";
        copyBtn.className = "btn btn-sm btn-primary";
        copyBtn.textContent = "Copy";
        copyBtn.addEventListener("click", async () => {
          const ok = await copyTextSafe(item.text);
          if (ok) {
            copyBtn.textContent = "Đã copy ✓";
            showToast("Đã copy vào bộ nhớ tạm!", "success", 2000);
            setTimeout(() => { copyBtn.textContent = "Copy"; }, 1800);
          } else {
            showToast("Trình duyệt chặn tự copy — hãy bôi đen để copy.", "error");
          }
        });
        actions.appendChild(copyBtn);
      }

      const delBtn = document.createElement("button");
      delBtn.type = "button";
      delBtn.className = "icon-btn";
      delBtn.title = "Ẩn khỏi danh sách (không xóa file trên máy tính)";
      delBtn.setAttribute("aria-label", "Xóa khỏi danh sách");
      delBtn.textContent = "✕";
      delBtn.addEventListener("click", async () => {
        try {
          await api(`/api/items/${encodeURIComponent(item.id)}?delete_file=false`, { method: "DELETE" });
          removeItemLocal(item.id);
        } catch (err) {
          showToast(err.message, "error");
        }
      });
      actions.appendChild(delBtn);

      card.appendChild(actions);
      frag.appendChild(card);
    }

    el.itemsList.appendChild(frag);
  }

  // ---- Devices & Info Rendering ----
  function renderDevices(devices) {
    if (!Array.isArray(devices) || devices.length === 0) {
      el.devicesBar.hidden = true;
      return;
    }
    el.devicesBar.hidden = false;
    el.devicesList.textContent = "";
    const uniqueLabels = [];
    for (const d of devices) {
      const icon = d.type === "phone" ? "📱" : d.type === "laptop" ? "💻" : "📡";
      const chip = document.createElement("span");
      chip.className = "device-chip";
      chip.textContent = `${icon} ${d.name}`;
      el.devicesList.appendChild(chip);
      uniqueLabels.push(d.name);
    }
    if (el.connStatus.classList.contains("conn-online")) {
      el.connLabel.textContent = `Đã kết nối • ${devices.length} thiết bị`;
      el.connStatus.title = uniqueLabels.join(", ");
    }
  }

  function applyConfigUI(cfg) {
    if (!cfg) return;
    el.currentSaveDir.textContent = cfg.save_dir;
    el.currentSaveDir.title = cfg.save_dir;
    el.subfolderBadge.hidden = !cfg.subfolder_by_date;
    el.inputSaveDir.value = cfg.save_dir;
    el.chkSubfolderDate.checked = Boolean(cfg.subfolder_by_date);
    el.chkPinEnabled.checked = Boolean(cfg.pin_enabled);
    el.pinConfigBox.hidden = !cfg.pin_enabled;
    el.pinConfigStatus.textContent = cfg.pin_enabled
      ? "Mã PIN đang bật. Nhập 4 số mới nếu muốn đổi PIN."
      : cfg.has_pin
        ? "Đang tắt (đã có mã PIN lưu sẵn)."
        : "Nhập 4 chữ số rồi bấm Áp dụng PIN.";
  }

  function renderInfo(info) {
    state.info = info;
    applyConfigUI(info.config);
    renderDevices(info.devices);

    // Quick open-folder button is most useful when using on Laptop (localhost)
    el.btnQuickOpenDir.hidden = !info.is_localhost;
    el.btnPickNative.hidden = !info.is_localhost;
    el.btnOpenFolderModal.hidden = !info.is_localhost;

    // Windows autostart & firewall buttons
    if (info.autostart?.supported) {
      el.autostartRow.hidden = false;
      el.chkAutostart.checked = Boolean(info.autostart.enabled);
    } else {
      el.autostartRow.hidden = true;
    }
    if (el.firewallRow) {
      el.firewallRow.hidden = !(info.is_windows && info.is_localhost);
    }
    if (el.settingsVerBadge && info.version) {
      el.settingsVerBadge.textContent = `v${info.version}`;
    }
    if (el.verCurrent && info.version) {
      el.verCurrent.textContent = `v${info.version}`;
    }

    // Device nickname
    el.inputDeviceNick.value = getSavedDeviceNick();
    el.inputDeviceNick.placeholder = info.client_device?.name || "Tên thiết bị";

    // Quick Presets
    el.presetsWrap.textContent = "";
    for (const preset of info.presets || []) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "preset-chip";
      btn.textContent = preset.label;
      btn.title = preset.path;
      btn.addEventListener("click", () => saveStorageDir(preset.path));
      el.presetsWrap.appendChild(btn);
    }

    // Default QR mode
    state.qrMode = info.network?.mdns_active ? "mdns" : "ip";
    updateQrDisplay();
  }

  // ---- 1-Click Auto-Update (PC & Android APK) ----
  function isInsideAndroidApp() {
    return typeof window.LanShareAndroid === "object" && window.LanShareAndroid !== null;
  }

  async function checkForUpdates(silent = false) {
    if (!silent) {
      el.updateStatusMsg.textContent = "Đang kiểm tra phiên bản mới nhất trên GitHub...";
      el.btnCheckUpdateNow.disabled = true;
    }
    try {
      const data = await api("/api/update/check");
      el.verCurrent.textContent = `v${data.current_version}`;
      el.verLatest.textContent = `v${data.latest_version}`;

      if (data.changelog) {
        el.updateChangelogBox.hidden = false;
        el.updateChangelogText.textContent = data.changelog;
      } else {
        el.updateChangelogBox.hidden = true;
      }

      const inAndroid = isInsideAndroidApp();
      const canPcUpdate = Boolean(data.has_update && data.can_self_update && state.info?.is_localhost);

      el.btnApplyPcUpdate.hidden = !canPcUpdate;
      el.btnTriggerAndroidUpdate.hidden = !inAndroid;
      if (data.android_url && !inAndroid) {
        el.linkDownloadApk.href = data.android_url;
        el.linkDownloadApk.hidden = false;
      } else {
        el.linkDownloadApk.hidden = true;
      }

      if (data.has_update) {
        el.updateDot.hidden = false;
        el.updateBanner.hidden = false;
        el.updateBannerTitle.textContent = `Có bản cập nhật mới v${data.latest_version}!`;
        el.updateBannerSub.textContent = state.info?.is_localhost
          ? "Bấm Cập nhật ngay để tự nâng cấp PC trong vài giây."
          : "Mở trên ThinkPad để cập nhật PC, hoặc bấm cập nhật app Android.";
        el.updateStatusMsg.textContent = `Đã có bản mới v${data.latest_version} (hiện tại v${data.current_version}).`;
      } else {
        el.updateDot.hidden = true;
        el.updateBanner.hidden = true;
        el.updateStatusMsg.textContent = `Bạn đang dùng phiên bản mới nhất (v${data.current_version}).`;
      }
      return data;
    } catch (err) {
      if (!silent) {
        el.updateStatusMsg.textContent = err.message || "Chưa kết nối được tới máy chủ cập nhật (kiểm tra internet).";
      }
      return null;
    } finally {
      if (!silent) el.btnCheckUpdateNow.disabled = false;
    }
  }

  async function applyPcSelfUpdate() {
    el.btnApplyPcUpdate.disabled = true;
    el.btnCheckUpdateNow.disabled = true;
    el.updateProgressWrap.hidden = false;
    el.updateProgressFill.style.width = "12%";
    el.updateProgressLabel.textContent = "Đang tải LanShare.exe mới và kiểm tra SHA-256...";

    const pollTimer = setInterval(async () => {
      try {
        const st = await api("/api/update/status");
        if (typeof st.progress === "number") {
          el.updateProgressFill.style.width = `${st.progress}%`;
        }
        if (st.status) el.updateProgressLabel.textContent = st.status;
      } catch (_) {}
    }, 450);

    try {
      const res = await api("/api/update/apply", { method: "POST" });
      clearInterval(pollTimer);
      el.updateProgressFill.style.width = "100%";
      el.updateProgressLabel.textContent = `Đã cài xong v${res.version}! Đang khởi động lại LanShare...`;

      // Wait until the new LanShare.exe finishes restarting, then reload page cleanly
      const startedWait = Date.now();
      const waitReconnect = async () => {
        while (Date.now() - startedWait < 20000) {
          await new Promise((r) => setTimeout(r, 900));
          try {
            const ping = await fetch("/api/ping?t=" + Date.now(), { cache: "no-store" });
            if (ping.ok) {
              location.reload();
              return;
            }
          } catch (_) {}
        }
        location.reload();
      };
      waitReconnect();
    } catch (err) {
      clearInterval(pollTimer);
      el.btnApplyPcUpdate.disabled = false;
      el.btnCheckUpdateNow.disabled = false;
      el.updateProgressWrap.hidden = true;
      el.updateStatusMsg.textContent = err.message || "Cập nhật thất bại.";
    }
  }

  // ---- QR Modal ----
  function updateQrDisplay() {
    if (!state.info?.network) return;
    const net = state.info.network;
    const useMdns = state.qrMode === "mdns" && net.mdns_active;
    const targetUrl = useMdns ? net.mdns_url : net.ip_url;

    el.btnQrMdns.classList.toggle("active", useMdns);
    el.btnQrMdns.disabled = !net.mdns_active;
    el.btnQrMdns.title = net.mdns_active ? net.mdns_url : (net.mdns_error || "mDNS chưa hoạt động");
    el.btnQrIp.classList.toggle("active", !useMdns);

    el.qrUrlText.textContent = targetUrl;
    el.qrImage.src = `/api/qr.svg?url=${encodeURIComponent(targetUrl)}`;

    const otherUrls = [net.mdns_url, ...(net.ip_urls || [])].filter((u) => u && u !== targetUrl);
    el.altUrlsList.textContent = "";
    if (otherUrls.length > 0) {
      el.altUrlsWrap.hidden = false;
      for (const u of otherUrls) {
        const chip = document.createElement("button");
        chip.type = "button";
        chip.className = "preset-chip";
        chip.textContent = u;
        chip.addEventListener("click", async () => {
          await copyTextSafe(u);
          showToast(`Đã copy ${u}`, "success", 2000);
        });
        el.altUrlsList.appendChild(chip);
      }
    } else {
      el.altUrlsWrap.hidden = true;
    }
  }

  // ---- Storage Folder Actions ----
  function setSaveDirStatus(message, isError = false) {
    if (!el.saveDirStatus) return;
    el.saveDirStatus.hidden = !message;
    el.saveDirStatus.textContent = message || "";
    el.saveDirStatus.style.color = isError ? "var(--danger)" : "var(--success)";
  }

  async function saveStorageDir(pathStr) {
    try {
      const res = await api("/api/config/save-dir", {
        method: "POST",
        body: JSON.stringify({ path: pathStr, create_if_missing: true }),
      });
      applyConfigUI(res.config);
      setSaveDirStatus(`Đã lưu thư mục: ${res.save_dir}`, false);
      showToast(`Đã đổi thư mục lưu sang: ${res.save_dir}`, "success");
    } catch (err) {
      setSaveDirStatus(err.message, true);
      showToast(err.message, "error");
    }
  }

  async function openHostFolder(itemId = null) {
    try {
      const q = itemId ? `?item_id=${encodeURIComponent(itemId)}` : "";
      const res = await api(`/api/open-folder${q}`, { method: "POST" });
      if (res?.path) {
        showToast(`Đã mở thư mục: ${res.path}`, "info", 2200);
      }
    } catch (err) {
      showToast(err.message, "error");
    }
  }

  async function loadFolderBrowser(pathStr) {
    try {
      const data = await api(`/api/browse-folders?path=${encodeURIComponent(pathStr || "")}`);
      state.fbPath = data.current || "";
      state.fbParent = data.parent;
      el.fbCurrentPath.textContent = state.fbPath || "Danh sách ổ đĩa";
      el.fbCurrentPath.title = state.fbPath;
      el.btnFbUp.disabled = state.fbParent === null;
      el.btnFbChooseCurrent.disabled = !state.fbPath;

      el.fbList.textContent = "";
      if (!data.entries || data.entries.length === 0) {
        const empty = document.createElement("div");
        empty.className = "fb-item";
        empty.textContent = "(Không có thư mục con)";
        el.fbList.appendChild(empty);
        return;
      }

      for (const entry of data.entries) {
        const btn = document.createElement("button");
        btn.type = "button";
        btn.className = "fb-item";
        btn.textContent = `📁 ${entry.name}`;
        btn.addEventListener("click", () => loadFolderBrowser(entry.path));
        el.fbList.appendChild(btn);
      }
    } catch (err) {
      showToast(err.message, "error");
    }
  }

  // ---- Auto-Reconnecting WebSocket ----
  function setConnUI(status, text) {
    el.connStatus.classList.remove("conn-online", "conn-connecting", "conn-offline");
    el.connStatus.classList.add(`conn-${status}`);
    el.connLabel.textContent = text;
  }

  function connectWebSocket() {
    clearTimeout(state.wsReconnectTimer);
    clearInterval(state.wsPingTimer);

    if (state.ws && (state.ws.readyState === WebSocket.OPEN || state.ws.readyState === WebSocket.CONNECTING)) {
      return;
    }

    const proto = location.protocol === "https:" ? "wss:" : "ws:";
    const nick = encodeURIComponent(getSavedDeviceNick().trim());
    const wsUrl = `${proto}//${location.host}/ws${nick ? `?name=${nick}` : ""}`;
    setConnUI("connecting", "Đang kết nối...");

    const ws = new WebSocket(wsUrl);
    state.ws = ws;

    ws.addEventListener("open", () => {
      state.wsRetryMs = 800;
      setConnUI("online", "Đã kết nối");
      state.wsPingTimer = setInterval(() => {
        if (ws.readyState === WebSocket.OPEN) {
          ws.send("ping");
        }
      }, 20000);
    });

    ws.addEventListener("message", (evt) => {
      if (evt.data === "pong") return;
      try {
        const msg = JSON.parse(evt.data);
        if (msg.event === "item_added" && msg.data) {
          upsertItem(msg.data);
        } else if (msg.event === "item_deleted" && msg.data?.id) {
          removeItemLocal(msg.data.id);
        } else if (msg.event === "history_cleared") {
          state.items = [];
          state.selectedIds.clear();
          renderFeed();
        } else if (msg.event === "config_updated" && msg.data) {
          if (state.info) state.info.config = msg.data;
          applyConfigUI(msg.data);
        } else if (msg.event === "devices_updated" && msg.data?.devices) {
          renderDevices(msg.data.devices);
        }
      } catch (_) {}
    });

    ws.addEventListener("close", (evt) => {
      clearInterval(state.wsPingTimer);
      if (evt.code === 4401) {
        setConnUI("offline", "Cần mã PIN");
        openPinUnlock();
        return;
      }
      setConnUI("connecting", "Đang kết nối lại...");
      const delay = state.wsRetryMs;
      state.wsRetryMs = Math.min(state.wsRetryMs * 1.6, 6000);
      state.wsReconnectTimer = setTimeout(connectWebSocket, delay);
    });

    ws.addEventListener("error", () => {
      try { ws.close(); } catch (_) {}
    });
  }

  // Instantly reconnect when waking up S25 screen or returning to app tab
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") {
      if (!state.ws || state.ws.readyState !== WebSocket.OPEN) {
        state.wsRetryMs = 500;
        connectWebSocket();
      }
      // Refresh items silently in case files arrived while screen slept
      api("/api/items").then((d) => {
        if (d?.items) {
          state.items = d.items;
          renderFeed();
        }
      }).catch(() => {});
    }
  });

  window.addEventListener("online", () => {
    state.wsRetryMs = 500;
    connectWebSocket();
  });

  // ---- Event Listeners ----
  function bindEvents() {
    // Dropzone click & keyboard
    el.dropzone.addEventListener("click", () => el.fileInput.click());
    el.dropzone.addEventListener("keydown", (e) => {
      if (e.key === "Enter" || e.key === " ") {
        e.preventDefault();
        el.fileInput.click();
      }
    });
    el.fileInput.addEventListener("change", () => {
      if (el.fileInput.files?.length) {
        uploadFilesBatch(el.fileInput.files);
        el.fileInput.value = "";
      }
    });

    // Full-window drag & drop
    window.addEventListener("dragenter", (e) => {
      if (!e.dataTransfer?.types?.includes("Files")) return;
      e.preventDefault();
      state.dragCounter += 1;
      el.windowDropOverlay.hidden = false;
      el.dropzone.classList.add("is-dragover");
    });

    window.addEventListener("dragover", (e) => {
      if (!e.dataTransfer?.types?.includes("Files")) return;
      e.preventDefault();
      e.dataTransfer.dropEffect = "copy";
    });

    window.addEventListener("dragleave", (e) => {
      if (!e.dataTransfer?.types?.includes("Files")) return;
      state.dragCounter = Math.max(0, state.dragCounter - 1);
      if (state.dragCounter === 0) {
        el.windowDropOverlay.hidden = true;
        el.dropzone.classList.remove("is-dragover");
      }
    });

    window.addEventListener("drop", (e) => {
      e.preventDefault();
      state.dragCounter = 0;
      el.windowDropOverlay.hidden = true;
      el.dropzone.classList.remove("is-dragover");
      if (e.dataTransfer?.files?.length) {
        uploadFilesBatch(e.dataTransfer.files);
      }
    });

    // Global Ctrl+V / Cmd+V paste images or files on ThinkPad!
    window.addEventListener("paste", (e) => {
      const items = e.clipboardData?.items;
      if (!items) return;
      const pastedFiles = [];
      for (const it of items) {
        if (it.kind === "file") {
          const f = it.getAsFile();
          if (f) {
            // Give pasted clipboard screenshots a nice timestamped filename
            const named = f.name && f.name !== "image.png"
              ? f
              : new File([f], `Screenshot_${new Date().toISOString().replace(/[:.]/g, "-").slice(0, 19)}.png`, { type: f.type || "image/png" });
            pastedFiles.push(named);
          }
        }
      }
      if (pastedFiles.length > 0) {
        e.preventDefault();
        uploadFilesBatch(pastedFiles);
      }
    });

    // Text share form (auto-grow textarea + Ctrl+Enter submit)
    el.textInput.addEventListener("input", () => {
      el.textInput.style.height = "auto";
      el.textInput.style.height = `${Math.min(el.textInput.scrollHeight, 150)}px`;
    });

    el.textInput.addEventListener("keydown", (e) => {
      if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
        e.preventDefault();
        el.textForm.requestSubmit();
      }
    });

    el.textForm.addEventListener("submit", async (e) => {
      e.preventDefault();
      const text = el.textInput.value.trim();
      if (!text) return;
      const sender = getCurrentSenderInfo();
      try {
        const res = await api("/api/text", {
          method: "POST",
          body: JSON.stringify({
            text,
            sender_name: sender.name,
            sender_type: sender.type,
          }),
        });
        el.textInput.value = "";
        el.textInput.style.height = "auto";
        if (res?.item) upsertItem(res.item);
        showToast("Đã gửi văn bản!", "success", 2000);
      } catch (err) {
        showToast(err.message, "error");
      }
    });

    // Filter tabs
    for (const tab of document.querySelectorAll(".tab-chip")) {
      tab.addEventListener("click", () => {
        state.filter = tab.dataset.filter || "all";
        for (const t of document.querySelectorAll(".tab-chip")) {
          const active = t === tab;
          t.classList.toggle("active", active);
          t.setAttribute("aria-selected", String(active));
        }
        renderFeed();
      });
    }

    // Multi-select toggle
    el.btnToggleSelect.addEventListener("click", () => {
      state.selectMode = !state.selectMode;
      if (!state.selectMode) state.selectedIds.clear();
      renderFeed();
    });

    // Quick Storage Strip actions
    el.btnQuickChangeDir.addEventListener("click", async () => {
      if (state.info?.is_localhost) {
        try {
          const res = await api("/api/pick-folder-native", { method: "POST" });
          if (res.ok && res.config) {
            applyConfigUI(res.config);
            showToast(`Đã đổi thư mục lưu sang: ${res.save_dir}`, "success");
            return;
          }
          if (res.cancelled) return;
        } catch (_) {}
      }
      el.settingsDialog.showModal();
    });

    el.btnQuickOpenDir.addEventListener("click", () => openHostFolder());

    // QR Dialog — always refresh current Wi-Fi IP & mDNS when opened
    el.btnOpenQr.addEventListener("click", async () => {
      updateQrDisplay();
      el.qrDialog.showModal();
      try {
        const fresh = await api("/api/info");
        if (fresh) {
          state.info = fresh;
          updateQrDisplay();
        }
      } catch (_) {}
    });
    el.btnQrMdns.addEventListener("click", () => {
      state.qrMode = "mdns";
      updateQrDisplay();
    });
    el.btnQrIp.addEventListener("click", () => {
      state.qrMode = "ip";
      updateQrDisplay();
    });
    el.btnCopyQrUrl.addEventListener("click", async () => {
      const ok = await copyTextSafe(el.qrUrlText.textContent || "");
      el.btnCopyQrUrl.textContent = ok ? "Đã copy ✓" : "Copy";
      setTimeout(() => { el.btnCopyQrUrl.textContent = "Copy"; }, 1800);
    });

    // Settings Dialog
    el.btnOpenSettings.addEventListener("click", () => {
      updateThemeUI();
      el.settingsDialog.showModal();
    });

    el.btnApplySaveDir.addEventListener("click", () => {
      const pathStr = el.inputSaveDir.value.trim();
      if (pathStr) saveStorageDir(pathStr);
    });

    el.btnPickNative.addEventListener("click", async () => {
      try {
        const res = await api("/api/pick-folder-native", { method: "POST" });
        if (res.ok && res.config) {
          applyConfigUI(res.config);
          el.settingsDialog.close();
          showToast(`Đã đổi thư mục lưu sang: ${res.save_dir}`, "success");
        }
      } catch (err) {
        showToast(err.message, "error");
      }
    });

    el.btnOpenFolderModal.addEventListener("click", () => openHostFolder());

    el.btnToggleBrowser.addEventListener("click", () => {
      el.folderBrowser.hidden = !el.folderBrowser.hidden;
      if (!el.folderBrowser.hidden) {
        loadFolderBrowser(el.inputSaveDir.value.trim() || "");
      }
    });

    el.btnFbUp.addEventListener("click", () => {
      if (state.fbParent !== null) {
        loadFolderBrowser(state.fbParent);
      }
    });

    el.btnFbChooseCurrent.addEventListener("click", () => {
      if (state.fbPath) {
        saveStorageDir(state.fbPath);
        el.folderBrowser.hidden = true;
      }
    });

    el.btnFbMkdir.addEventListener("click", async () => {
      const name = el.inputNewFolder.value.trim();
      if (!name || !state.fbPath) return;
      try {
        const res = await api("/api/mkdir", {
          method: "POST",
          body: JSON.stringify({ parent: state.fbPath, name }),
        });
        el.inputNewFolder.value = "";
        await loadFolderBrowser(res.path);
      } catch (err) {
        showToast(err.message, "error");
      }
    });

    el.chkSubfolderDate.addEventListener("change", async () => {
      try {
        const res = await api("/api/config/settings", {
          method: "POST",
          body: JSON.stringify({ subfolder_by_date: el.chkSubfolderDate.checked }),
        });
        applyConfigUI(res.config);
      } catch (err) {
        el.chkSubfolderDate.checked = !el.chkSubfolderDate.checked;
        showToast(err.message, "error");
      }
    });

    el.chkAutostart.addEventListener("change", async () => {
      try {
        await api("/api/config/settings", {
          method: "POST",
          body: JSON.stringify({ autostart: el.chkAutostart.checked }),
        });
      } catch (err) {
        el.chkAutostart.checked = !el.chkAutostart.checked;
        showToast(err.message, "error");
      }
    });

    el.btnSaveDeviceNick.addEventListener("click", () => {
      const nick = el.inputDeviceNick.value.trim();
      try {
        if (nick) localStorage.setItem("lanshare_device_name", nick);
        else localStorage.removeItem("lanshare_device_name");
      } catch (_) {}
      // Reconnect WS with updated device nickname
      if (state.ws) {
        try { state.ws.close(); } catch (_) {}
      }
      el.settingsDialog.close();
      showToast("Đã cập nhật tên thiết bị!", "success", 2200);
    });

    // Optional 4-digit PIN settings
    el.chkPinEnabled.addEventListener("change", async () => {
      const wantsEnabled = el.chkPinEnabled.checked;
      el.pinConfigBox.hidden = !wantsEnabled;
      if (!wantsEnabled) {
        try {
          const res = await api("/api/config/pin", {
            method: "POST",
            body: JSON.stringify({ enabled: false }),
          });
          applyConfigUI(res.config);
        } catch (err) {
          el.chkPinEnabled.checked = true;
          el.pinConfigBox.hidden = false;
          el.pinConfigStatus.textContent = err.message;
        }
      } else if (state.info?.config?.has_pin) {
        try {
          const res = await api("/api/config/pin", {
            method: "POST",
            body: JSON.stringify({ enabled: true }),
          });
          applyConfigUI(res.config);
        } catch (err) {
          el.pinConfigStatus.textContent = err.message;
        }
      } else {
        el.inputNewPin.focus();
      }
    });

    el.btnSavePin.addEventListener("click", async () => {
      const pin = el.inputNewPin.value.trim();
      if (!/^\d{4}$/.test(pin)) {
        el.pinConfigStatus.textContent = "Mã PIN phải gồm đúng 4 chữ số (0-9).";
        return;
      }
      try {
        const res = await api("/api/config/pin", {
          method: "POST",
          body: JSON.stringify({ enabled: true, pin }),
        });
        el.inputNewPin.value = "";
        applyConfigUI(res.config);
        el.pinConfigStatus.textContent = "Đã bật bảo vệ bằng mã PIN 4 số!";
      } catch (err) {
        el.pinConfigStatus.textContent = err.message;
      }
    });

    // Theme 3-state buttons
    for (const btn of document.querySelectorAll(".theme-opt")) {
      btn.addEventListener("click", () => {
        applyTheme(btn.dataset.theme || "system", true);
      });
    }

    // Clear history confirmation modal
    el.btnOpenClear.addEventListener("click", () => {
      el.chkDeleteFilesDisk.checked = false;
      el.clearDialog.showModal();
    });

    el.clearDialog.addEventListener("close", async () => {
      const choice = el.clearDialog.returnValue;
      el.clearDialog.returnValue = "";
      if (choice !== "confirm") return;
      const deleteFiles = el.chkDeleteFilesDisk.checked;
      try {
        await api(`/api/items/clear?delete_files=${deleteFiles}`, { method: "POST" });
        state.items = [];
        state.selectedIds.clear();
        renderFeed();
        showToast(
          deleteFiles ? "Đã dọn danh sách và xóa file trên máy tính." : "Đã dọn sạch danh sách hiển thị.",
          "success"
        );
      } catch (err) {
        showToast(err.message, "error");
      }
    });

    // Update Modal & Banner actions
    const openUpdateModal = () => {
      el.updateDialog.showModal();
      checkForUpdates(false);
    };
    el.btnOpenUpdate?.addEventListener("click", openUpdateModal);
    el.btnBannerUpdate?.addEventListener("click", openUpdateModal);
    el.btnCheckUpdateNow?.addEventListener("click", () => checkForUpdates(false));
    el.btnApplyPcUpdate?.addEventListener("click", applyPcSelfUpdate);
    el.btnTriggerAndroidUpdate?.addEventListener("click", () => {
      if (isInsideAndroidApp() && typeof window.LanShareAndroid.checkUpdate === "function") {
        el.updateDialog.close();
        window.LanShareAndroid.checkUpdate();
      }
    });

    // 1-click Windows Firewall setup inside Settings
    el.btnSetupFirewall?.addEventListener("click", async () => {
      try {
        await api("/api/firewall/setup", { method: "POST" });
        setSaveDirStatus("Đã mở hộp thoại cấp quyền Administrator để cấu hình Firewall & Private Wi-Fi!", false);
      } catch (err) {
        setSaveDirStatus(err.message, true);
      }
    });

    // PIN Keypad clicks & keyboard typing
    el.pinDialog.addEventListener("cancel", (e) => {
      // Prevent dismissing PIN gate when locked
      e.preventDefault();
    });
    for (const btn of el.pinDialog.querySelectorAll(".key-btn")) {
      btn.addEventListener("click", () => handlePinKey(btn.dataset.key));
    }
    window.addEventListener("keydown", (e) => {
      if (!el.pinDialog.open) return;
      if (/^\d$/.test(e.key)) handlePinKey(e.key);
      else if (e.key === "Backspace") handlePinKey("back");
      else if (e.key === "Escape") e.preventDefault();
    });
  }

  // ---- Bootstrap ----
  async function bootstrapApp() {
    const auth = await api("/api/auth/status");
    if (auth.pin_enabled && !auth.authenticated) {
      openPinUnlock();
      return;
    }

    const [info, listData] = await Promise.all([api("/api/info"), api("/api/items")]);
    renderInfo(info);
    state.items = listData.items || [];
    renderFeed();
    connectWebSocket();

    // Auto-open QR or Update modal if launched from Windows System Tray
    const params = new URLSearchParams(location.search);
    if (params.get("qr") === "1") {
      updateQrDisplay();
      el.qrDialog.showModal();
      history.replaceState({}, "", "/");
    } else if (params.get("update") === "1") {
      el.updateDialog.showModal();
      checkForUpdates(false);
      history.replaceState({}, "", "/");
    } else {
      // Non-blocking background check for newer GitHub releases
      setTimeout(() => checkForUpdates(true), 2200);
    }
  }

  // Register PWA Service Worker
  if ("serviceWorker" in navigator) {
    navigator.serviceWorker.register("/sw.js").catch(() => {});
  }

  installDialogLightDismissFallback();
  updateThemeUI();
  bindEvents();
  bootstrapApp().catch((err) => {
    setConnUI("offline", "Không kết nối được");
    showToast(err.message || "Lỗi khởi tạo kết nối", "error");
  });
})();
