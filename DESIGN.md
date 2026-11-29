# Giao diện Nixio

Nixio dùng giao diện **Precision Creative Workstation** trung tính ở cả chế độ Sáng và Tối: thanh tiêu đề gọn một hàng có trạng thái dự án và nút ẩn/hiện cột, thanh công cụ dọc 44 px chia nhóm theo luồng việc (Điều hướng / Nhận diện & Mặt nạ / Chỉnh sửa ảnh) với icon SVG nét đồng nhất 1.5 px, bàn vẽ lưới chấm tối đa diện tích, thanh trạng thái đáy hiển thị thông số trực tiếp và Inspector thu gọn dạng Accordion. Trang truyện luôn là trung tâm thị giác — không dùng hiệu ứng kính mờ trang trí, gradient nền hay thẻ lồng nhiều lớp.

## Bảng màu ngữ nghĩa

| Vai trò | Light | Dark |
|---|---|---|
| Nền ứng dụng (`--bg`) | `#F2F4F7` | `#111317` |
| Bàn vẽ (`--canvas`) | `#E5E9EF` | `#0D0F12` |
| Bề mặt panel (`--surface`) | `#FFFFFF` | `#181B20` |
| Bề mặt cấp 2 (`--surface-2`) | `#F7F8FA` | `#1E2228` |
| Thanh tiêu đề (`--header-bg`) | `#FFFFFF` | `#111317` |
| Chữ chính (`--ink`) | `#18212F` | `#E8EBEF` |
| Chữ phụ (`--muted`) | `#536071` | `#A0A8B5` |
| Nhấn nền/viền (`--accent`) | `#0F9D76` | `#14B88A` |
| Nhấn cho chữ AA (`--accent-text`) | `#0A7356` | `#14B88A` |
| Cảnh báo (`--warn`) | `#B45309` | `#F59E0B` |
| Lỗi (`--danger`) | `#C82D3B` | `#F16A75` |
| Thông tin (`--info`) | `#0284C7` | `#38BDF8` |
| Viền (`--line`) | `#DDE2E8` | `#2B3038` |

Màu nhấn chỉ dùng cho hành động chính, trạng thái đang chọn và tiêu điểm bàn phím. Chế độ Sáng tách `--accent-text` (`#0A7356`) khỏi `--accent` (`#0F9D76`) để chữ nhấn luôn đạt tương phản WCAG 2.2 AA trên cả `--surface`, `--surface-2` và `--accent-soft`.

## Kiểu chữ và bố cục

- Font: Inter nếu hệ thống đã cài, nối tiếp bằng font hệ thống hỗ trợ tiếng Việt và tiếng Nhật (`Noto Sans`, `Hiragino Kaku Gothic ProN`); cỡ gốc `13 px`, mọi số đo toạ độ/cỡ chữ/thu phóng/thời gian dùng `tabular-nums`.
- Desktop (`> 1020 px`): 3 cột cố định theo chiều cao khung nhìn (`--sidebar-w: 268px` / `244px` ở `≤ 1280px`, bàn vẽ chiếm toàn bộ phần giữa, `--inspector-w: 304px` / `280px` ở `≤ 1280px`). Người dùng có thể thu gọn độc lập cột Trang và bảng Thuộc tính ngay trên thanh tiêu đề (trạng thái lưu cục bộ qua `src/workspace-ui.js`).
- Trung bình (`≤ 1020 px`): cột Trang và bảng Thuộc tính xếp dưới bàn vẽ; thanh hành động tiêu đề cuộn ngang gọn không chồng lên nhãn thương hiệu.
- Di động (`≤ 640 px`): thanh công cụ 44 px chuyển thành dải ngang phía trên bàn vẽ (`aria-orientation="horizontal"`), giữ đầy đủ nhóm công cụ bằng vạch phân tách dọc.
- **Trợ lý AI (Harness v3)**: ngăn kéo bên phải hỗ trợ chuyển độ rộng tiêu chuẩn (`420 px`) và mở rộng (`560 px`); toàn bộ cấu hình an toàn, kỹ năng, kế toán token và bản ghi phát lại gom vào ngăn cấu hình thu gọn mặc định (kèm nhãn tóm tắt trạng thái) để dòng hội thoại chiếm ưu thế.
- **Thư viện chương & Hộp thoại**: Thư viện mở bố cục 2 cột rõ ràng (Danh sách truyện / Chương & thao tác); bảng Rà trước khi xuất (QA) phân biệt màu viền trái theo mức độ nghiêm trọng và giảm độ nổi cho mục đã xử lý; mọi hộp thoại tự cuộn khi chiều cao màn hình ngắn.
- **Trợ năng**: Mọi điều khiển đều có `:focus-visible`, nhãn cho trình đọc màn hình, live region, hỗ trợ đầy đủ 3 ngôn ngữ (`vi`, `en`, `ja`) và tôn trọng `prefers-reduced-motion`.

Nguồn triển khai nằm trong [index.html](index.html), [src/style.css](src/style.css) và [src/workspace-ui.js](src/workspace-ui.js). Kiến trúc tiến trình, giao thức RPC và ranh giới tin cậy giữa renderer, Electron và worker C# được mô tả trong [docs/architecture.md](docs/architecture.md).
