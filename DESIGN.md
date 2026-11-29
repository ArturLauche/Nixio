# Giao diện Nixio — Monochrome Studio

Nixio áp dụng hệ thống thiết kế **Monochrome Studio** lấy cảm hứng từ sự kỷ luật thị giác của Vercel Geist và cấu trúc bàn làm việc sáng tạo mật độ cao của Figma ở cả hai chế độ Sáng và Tối được hiệu chỉnh độc lập. Trang truyện tranh và bản dịch luôn là trung tâm thị giác duy nhất; toàn bộ khung giao diện sử dụng thang xám trung tính thuần (không ám xanh lam, không màu nhấn trang trí, không hiệu ứng kính mờ hay thẻ lồng nhiều lớp).

## Hệ thống token màu sắc

| Vai trò | Light | Dark |
|---|---|---|
| Nền ứng dụng (`--bg`) | `#FAFAFA` | `#000000` |
| Nền bàn vẽ (`--canvas-bg`) | `#EEEEEE` | `#101010` |
| Lưới chấm bàn vẽ (`--canvas-dot`) | `#D6D6D6` | `#262626` |
| Bề mặt panel (`--surface`) | `#FFFFFF` | `#0A0A0A` |
| Bề mặt cấp 2 (`--surface-2`) | `#F5F5F5` | `#141414` |
| Trạng thái di chuột (`--surface-hover`) | `#F0F0F0` | `#1C1C1C` |
| Trạng thái đang chọn (`--surface-selected`) | `#EAEAEA` | `#262626` |
| Viền hairline (`--border` / `--border-strong`) | `#E5E5E5` / `#D4D4D4` | `#262626` / `#404040` |
| Chữ chính (`--ink`) | `#171717` | `#EDEDED` |
| Chữ phụ (`--muted` / `--subtle`) | `#666666` / `#737373` | `#A3A3A3` / `#858585` |
| Hành động chính (`--action-primary` / `--action-primary-ink`) | `#171717` / `#FFFFFF` | `#EDEDED` / `#0A0A0A` |
| Tiêu điểm & chọn trên canvas (`--accent` / `--accent-text`) | `#2580F5` / `#171717` | `#60A5FA` / `var(--accent)` |
| Thành công (`--success`) | `#15803D` | `#4ADE80` |
| Cảnh báo (`--warn`) | `#A16207` | `#FBBF24` |
| Lỗi / xóa (`--danger`) | `#DC2626` | `#F87171` |
| Thông tin (`--info`) | `#1D4ED8` | `#60A5FA` |

### Kỷ luật sử dụng màu
- **Khung ứng dụng hoàn toàn đơn sắc**: logo, điều hướng phân đoạn, nút hành động chính, thanh công cụ dọc, danh sách trang, bảng thuộc tính và Trợ lý AI dùng độ tương phản sắc độ (`#171717` / `#EDEDED`) và viền hairline `1px` thay cho màu thương hiệu sặc sỡ.
- **Màu chức năng có kiểm soát**: chỉ xuất hiện ở trạng thái ngữ nghĩa thật (lỗi, cảnh báo, thành công, nút xóa nguy hiểm), tiêu điểm bàn phím `:focus-visible`, và lớp chọn/tay kéo trên bàn vẽ (`--accent` và `#0284C7` cho chọn nhiều khung) để luôn nổi bật rõ ràng trên nền trang truyện đen trắng.
- **Tương phản WCAG 2.2 AA**: chế độ Sáng tách `--accent-text` (`#171717`) khỏi `--accent` (`#2580F5`) để mọi chữ nhấn đều đạt tương phản > 14:1 trên `--surface`, `--surface-2` và `--accent-soft`.

## Kiểu chữ, mật độ và bố cục

- **Kiểu chữ**: ưu tiên Geist / Inter cài sẵn trên hệ thống, nối tiếp font gốc hỗ trợ đầy đủ tiếng Việt, tiếng Anh và tiếng Nhật (`-apple-system`, `Segoe UI`, `Hiragino Sans`, `Yu Gothic UI`, `Noto Sans`); cỡ cơ sở `13 px`. Mọi chỉ số kỹ thuật (tọa độ, kích thước, tỷ lệ thu phóng, số trang, bộ đếm token/chi phí, thời gian thực thi công cụ) dùng `--font-mono` kèm `font-variant-numeric: tabular-nums`.
- **Thanh tiêu đề (`48 px`)**: nhãn Nixio đơn sắc, điều hướng phân đoạn `Biên tập / Thư viện chương`, nút thu gọn 2 cột bên, trạng thái dự án tinh gọn không đóng khung pill, cụm tiện ích nhẹ và nút `Xuất cả lượt` tương phản đảo màu.
- **Desktop (`> 1020 px`)**: 3 cột cố định theo `calc(100dvh - var(--header-h, 48px))` với `--sidebar-w: 272px` (`244px` ở `≤ 1280px`), thanh công cụ dọc `42px` chia nhóm (Điều hướng / Nhận diện & Mặt nạ / Chỉnh sửa ảnh), bàn vẽ lưới chấm `20px` trung tính, thanh trạng thái đáy `26px`, và `--inspector-w: 304px` (`276px` ở `≤ 1280px`). Hai cột bên có thanh kéo đổi kích thước và trạng thái thu gọn lưu cục bộ qua `src/workspace-ui.js`.
- **Trung bình (`≤ 1020 px`)**: bàn vẽ đẩy lên đầu (`order: -1`), hai cột bên xếp dưới theo dòng chảy dọc không tràn ngang.
- **Di động (`≤ 640 px`)**: thanh hành động tiêu đề cuộn ngang gọn trên một hàng; thanh công cụ chuyển sang hàng ngang phía trên bàn vẽ (`aria-orientation="horizontal"`).
- **Trợ lý AI (Harness v3)**: ngăn kéo bên phải (`412px` tiêu chuẩn, `560px` mở rộng) tách rõ ngăn cấu hình thu gọn, danh sách việc cần làm, chuỗi hội thoại đơn sắc, dấu vết gọi công cụ `.tool-trace`, thẻ kế hoạch/hỏi đáp/phê duyệt/duyệt thay đổi, bảng chi phí token và trình phát lại phiên.
- **Thư viện chương, Trình đọc & Hộp thoại**: lưới truyện tối giản, trình đọc giữ thanh điều khiển dính đầu trang và tôn vinh trang truyện; tất cả `<dialog>` dùng chung giải phẫu bo `12px`, tự cuộn trên màn hình ngắn (`max-height: calc(100dvh - 32px)`) và tôn trọng `prefers-reduced-motion`.

Nguồn triển khai nằm trong [index.html](index.html), [src/style.css](src/style.css) và [src/workspace-ui.js](src/workspace-ui.js). Kiến trúc tiến trình, giao thức RPC và ranh giới tin cậy được mô tả trong [docs/architecture.md](docs/architecture.md).
