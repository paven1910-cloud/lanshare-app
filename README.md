# LanShare v2.0 — App PC (Windows) & App Android (Samsung S25) có Auto-Update 1 chạm

Truyền dữ liệu (ảnh, video 4K nhiều GB, tài liệu, đường link) 2 chiều siêu nhanh giữa **ThinkPad X1 Carbon (Windows)** và **Samsung Galaxy S25 (Android)** qua mạng Wi-Fi nội bộ — không cần đăng nhập, tự tìm thấy nhau trên mọi mạng Wi-Fi (ở viện hay ở nhà), và cập nhật bản mới chỉ bằng **1 nút bấm**.

---

## Cài đặt lần đầu (chỉ làm đúng 1 lần duy nhất)

### 1. Trên Laptop Windows (ThinkPad X1 Carbon)
1. Tải đúng **1 file duy nhất** **`LanShare.exe`** từ mục [Releases mới nhất](https://github.com/paven1910-cloud/lanshare-app/releases/latest) và đặt vào một thư mục cố định (ví dụ `D:\Apps\LanShare\LanShare.exe`).
2. Nháy đúp chạy **`LanShare.exe`** *(không cần cài Python hay bất kỳ thứ gì khác)*.
   - Nếu Windows Defender SmartScreen hiện cảnh báo lần đầu (do file tự build chưa mua chứng chỉ thương mại): bấm **More info (Thông tin thêm)** → **Run anyway (Vẫn chạy)**.
3. Trên giao diện web vừa mở, bấm **Cài đặt** (hoặc chuột phải icon LanShare dưới khay hệ thống):
   - Bấm **Cấu hình Firewall** (1 lần, bấm *Yes*) để tự chuyển Wi-Fi hiện tại sang *Private* và mở cổng cho điện thoại.
   - Bật **Khởi động ngầm cùng Windows** để mở máy là dùng luôn.
   - Chọn **Thư mục lưu file** bạn muốn (nhớ cố định vào `config.json`).

### 2. Trên điện thoại Samsung Galaxy S25
1. Tải và cài **`LanShare.apk`** từ [Releases mới nhất](https://github.com/paven1910-cloud/lanshare-app/releases/latest).
2. Mở app **LanShare** trên S25 → app **tự động quét Wi-Fi (UDP + mDNS) và kết nối thẳng tới ThinkPad trong < 1 giây** — kể cả khi bạn mang laptop từ **viện về nhà** đổi Wi-Fi khác!
3. Bạn còn có thể chọn nhiều ảnh/video trong **Bộ sưu tập Samsung** → bấm **Chia sẻ → LanShare** để gửi thẳng sang ThinkPad.

---

## Cập nhật sau này (Update 1 chạm — không cần tải thủ công nữa)

Mỗi khi có phiên bản mới:
- **Trên ThinkPad:** Bấm nút **Cập nhật** ở góc trên (hoặc chuột phải icon dưới khay hệ thống → **Kiểm tra cập nhật**) → bấm **Cập nhật PC ngay (1 chạm)** → app tự tải, kiểm tra SHA-256, thay thế và khởi động lại sau 2 giây.
- **Trên Samsung S25:** Bấm nút **↑ v2.x.x / Cập nhật** ở góc trên bên phải app → bấm **Cập nhật ngay** → app tự tải APK mới, kiểm tra SHA-256 và mở nút **Cập nhật** cài đè giữ nguyên toàn bộ cài đặt.
