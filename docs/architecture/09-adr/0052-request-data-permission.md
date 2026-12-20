# ADR-0052: Quyền riêng "xem dữ liệu request", che ở management theo account của zone

- Trạng thái: **Chấp nhận** (2026-12-17)
- Liên quan: UC-09, F1.2.8, FR-1-24, OQ-50, OQ-68 ([04-false-positive](../../requirements/03-business-analysis/04-false-positive.md)),
  [ADR-0051](0051-origin-lockdown-by-secret-header.md)

## Bối cảnh

OQ-50 đã duyệt phương án (b): quyền riêng "xem dữ liệu request", mặc định chỉ quản trị bảo mật; ai không có quyền chỉ thấy rule và
hành động. Sản phẩm hiện không lưu payload; dữ liệu request đang có là địa chỉ client và path của event, địa chỉ, path và liên hệ
trong báo cáo chặn nhầm, và địa chỉ nằm trong tiêu đề incident do bước gom incident viết.

## Quyết định

1. **Virtual resource của metap** `waf.request_data`, action `read`. Quản trị cấp cho vai trò trong role editor như mọi quyền khác.
   Không cấp mặc định cho persona nào trong `m-bootstrap`.
2. **Ai có mặc định:** admin toàn hệ thống (operator), và admin của một account trên các zone của account đó (metap tính role theo
   phạm vi, `CheckResourceIn` với phạm vi account). Đây là "quản trị bảo mật" của đặc tả.
3. **Che ở management, trong một lớp backend** (`m-management/requestdata`) bọc event (read model từ Analytics), báo cáo chặn nhầm và
   incident. Quyền của mỗi bản ghi tính theo account của zone của nó; zone không đọc được hoặc không có account thì che.
4. **Che gì:** event mất `sourceIp`, `requestPath`; báo cáo chặn nhầm mất `sourceIp`, `requestPath`, `reporterContact`; tiêu đề
   incident thay địa chỉ bằng `…`. Bản ghi bị che có `requestDataMasked: true`. Rule, hành động, thời điểm, Ray ID giữ nguyên.
5. **Không lọc hay gộp theo trường bị che** khi không có quyền (403): đếm theo một địa chỉ cũng trả lời được câu hỏi "địa chỉ này có
   mặt không". Được phép khi có quyền ở mọi zone, hoặc khi bộ lọc giới hạn ở một zone mà người gọi có quyền.
6. **Ghi:** kết quả trả về sau khi ghi cũng bị che; nếu không xác định được quyền thì trả bản đã che (việc ghi đã xong).
   Người bị che không đổi được dữ liệu bị che: tiêu đề đã che gửi lại nguyên văn thì giữ bản đang lưu, giá trị khác hay chuyển
   zone thì 403/400.
7. **Hỏi cũng là xem:** JQL, sort, search và metric nhắc tới trường bị che (kể cả tiêu đề incident) bị từ chối như filter.
8. **Lịch sử bản ghi:** `audit-events` của incident và báo cáo chặn nhầm do `requestdata` phục vụ thay route chung của metap, vì
   metap chỉ che diff theo field policy.

## Phương án đã cân nhắc

| Phương án | Nhận xét |
|---|---|
| **Che ở management theo account của zone (chọn)** | Một chỗ cho mọi màn hình và API; dùng đúng mô hình role theo phạm vi của metap |
| Che ở a-api (read token mang cờ) | Chỉ che được event; báo cáo chặn nhầm và incident ở management vẫn phải che riêng |
| Field-level policy của metap | Không áp được cho read model ngoài database, và không thay được một phần tiêu đề |
| Ai xem được event thì xem được cả dữ liệu request (phương án a) | Đặc tả đã loại: lộ dữ liệu cá nhân cho người chỉ cần thống kê |

## Hệ quả

- Người không có quyền không chặn được địa chỉ từ incident hay cho địa chỉ qua từ báo cáo chặn nhầm bằng giá trị đã che; họ vẫn tự
  gõ địa chỉ được.
- Bảng "IP nguồn nhiều nhất" của Analytics cần quyền trên mọi zone, hoặc chọn một zone có quyền; portal hiện lời giải thích thay vì lỗi.
- Chưa có: audit "đã xem dữ liệu request", che theo trường khách tự khai, payload (sản phẩm chưa lưu).
