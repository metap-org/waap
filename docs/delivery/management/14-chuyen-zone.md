# Chuyển zone sang account khác (UC-82, 2026-12-25)

**Trạng thái: đã chốt và đã làm 2026-12-25** — chủ dự án để tự chọn; quyết định ở
[ADR-0058](../../architecture/09-adr/0058-zone-transfer.md).

Use case: UC-82. Đặc tả: F2.1.12 (**ZoneTransfer**), BR-57, OQ-94 trong
[07-offboarding](../../requirements/03-business-analysis/07-offboarding.md): owner cả hai org xác nhận, policy và cấu hình đi theo,
log, audit, hoá đơn ở lại org cũ, bí mật bị xoá và phải tạo lại, hiệu lực ngay. Trong waap, org là account.

## 1. Luồng

1. Admin account A mở zone, bấm **Chuyển sang account khác** và đọc những gì sẽ xảy ra. Bấm **Tạo mã**, portal hiện mã `zt_…` đúng một
   lần cùng hạn dùng (7 ngày). A đưa mã cho bên nhận bằng kênh của mình.
2. Trong lúc chờ, trang zone hiện "Đang chờ chuyển, đến …" kèm nút **Huỷ chuyển**. Tạo mã mới thì mã cũ hết dùng được. Gỡ zone cũng
   huỷ mã.
3. Admin account B vào danh sách zone, bấm **Nhận zone bằng mã**, dán mã. Nếu có quyền với nhiều account thì chọn account nhận. Bấm
   **Nhận zone**: zone vào account B ngay và portal mở trang zone đó. Nếu account B chưa xác minh domain thì có thông báo cần xác minh.

## 2. Ai được làm gì

| Bước | Quyền |
|---|---|
| `offerTransfer`, `cancelTransfer` (trên zone) | `delete` zone, như gỡ zone (persona Security Analyst không có) |
| `acceptTransfer` (cấp entity) | quyền `create` zone ở mức entity, và handler kiểm quyền tạo zone **trong account đích** theo scope account |

Bên nhận không cần (và không có) quyền gì ở account A: phần ghi dữ liệu do hệ thống làm sau khi hai bên đã xác nhận.

## 3. Cái gì đi, cái gì ở lại

| Đi theo zone | Ở lại account cũ | Bị xoá |
|---|---|---|
| Cài đặt zone (origin, TLS, nguồn IP, chế độ bảo vệ, Under Attack), rule, DDoS policy, IP list của zone | Sự kiện, scan job, finding, incident, phiên bản cấu hình, nhật ký; rule áp cho mọi zone của account cũ | Khoá origin (hai ô, gợi ý, ô đang dùng) và kết quả kiểm khoá origin; change request chưa quyết (huỷ); lịch quét của account cũ cho zone (scan job giữ lại, thôi chạy) |

Sự kiện nằm ở `a-api` theo zone, không theo account. Zone ghi `transferredAt` lúc chuyển; người có vai trò trong account mới (hoặc trên zone)
chỉ đọc được sự kiện **từ lúc đó**, giới hạn nằm trong token đọc (`<zone>@<ms>`) và `a-api` áp. Sự kiện trước đó thuộc account cũ, nhưng
account cũ không còn zone nên chỉ operator đọc được. Zone chuyển trước khi có trường này không có mốc.

Domain: zone dùng domain của account B cho apex (tạo mới nếu chưa có). Account B đã xác minh apex thì zone giữ `verified`; chưa thì zone
về `unverified`, vẫn ở trạng thái cũ và vẫn được bảo vệ, chờ B xác minh (ADR-0057). Nếu đây là zone cuối của account A dưới apex thì
domain của A bị đặt lại bằng chứng.

## 4. Lỗi

| Mã | Khi |
|---|---|
| `404 transfer_code_invalid` | mã sai, hết hạn, đã huỷ hoặc đã dùng (cùng một câu trả lời) |
| `409 transfer_same_account` | zone đã ở account đó |
| `409 account_closed` | account đích đã đóng |
| `409 zone_removed` | zone bị gỡ sau khi tạo mã |
| `403` | người nhận không có quyền tạo zone trong account đích |
| `422 plan_limit_reached` | gói của account đích hết chỗ cho zone |

## 5. Đã làm

- Management: trường `transferCodeHash`, `transferExpiresAt`, `transferOfferedBy` (migration 0016, client không ghi được, hash không vào
  audit); action `offerTransfer`, `cancelTransfer`, `acceptTransfer` (`zones/zone/transfer.go`); `RuleEditors.MayCreateZoneIn`.
- Portal: `ZoneTransfer.tsx` (nút trên trang zone, hộp nhận zone trên danh sách zone).
- Test: unit (luồng đủ, mã sai và hết hạn, account sai, mọi bước lỗi đều được báo, nhiều trang dữ liệu) và Postgres với vai trò theo
  account (`transfer_postgres_test.go`).

Chưa kiểm trên trình duyệt.
