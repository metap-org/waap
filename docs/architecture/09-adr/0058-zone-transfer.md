# ADR-0058: Chuyển zone sang account khác bằng mã chuyển

- Trạng thái: **Chấp nhận** (2026-12-25)
- Liên quan: UC-82, F2.1.12 (ZoneTransfer), BR-57, OQ-94, KB7-F1…KB7-F4, [thiết kế 14-chuyen-zone](../../delivery/management/14-chuyen-zone.md),
  ADR-0055, ADR-0057

## Bối cảnh

Từ ADR-0057, zone dùng domain của chính account và `accountId` của zone khoá: zone tạo ở đâu nằm ở đó. Bán website, sáp nhập hay tách
công ty cần chuyển zone sang account khác. Đặc tả (BR-57, OQ-94): owner **cả hai** account xác nhận; policy và cấu hình đi theo; log,
audit, hoá đơn ở lại account cũ; bí mật bị xoá và phải tạo lại; hiệu lực ngay. Khách trong một account không thấy account khác, nên bên
chuyển không chọn được account đích từ danh sách.

## Quyết định

1. **Mã chuyển dùng một lần** (như mã chuyển tên miền ở nhà đăng ký): action `offerTransfer` trên zone (cần quyền `delete` zone, như gỡ
   zone) trả mã `zt_…` (24 byte ngẫu nhiên) **một lần**; zone chỉ giữ SHA-256 của mã (`transferCodeHash`, không vào audit), hạn
   (`transferExpiresAt`, 7 ngày) và người tạo. Tạo lại thì mã cũ hết dùng được; `cancelTransfer` huỷ; gỡ zone cũng huỷ.
2. **Bên nhận xác nhận bằng mã**: action cấp entity `acceptTransfer` `{code, accountId}`. Người gọi phải đọc được account đích, account
   mở, khác account hiện tại, và có quyền **tạo zone trong account đó** (kiểm theo scope account, như tạo zone). Mã sai, hết hạn hay đã
   dùng cùng trả `404 transfer_code_invalid`.
3. **Chuyển trong một transaction**, dưới danh nghĩa hệ thống (người nhận không đọc được zone ở account cũ), và zone được tính vào hạn
   mức gói của account đích:
   - zone sang account đích, dùng domain của account đích cho apex (tạo nếu chưa có); zone giữ `verified` chỉ khi domain đó đã xác minh,
     ngược lại về `unverified` nhưng **trạng thái và bảo vệ giữ nguyên** (ADR-0057: không thừa hưởng bằng chứng của account khác);
   - rule, DDoS policy, IP list của zone đổi `accountId` theo;
   - khoá origin (cả hai ô, gợi ý, ô đang dùng) và kết quả kiểm khoá origin bị xoá (BR-57);
   - change request chưa quyết bị huỷ; lịch quét của account cũ cho zone này bị xoá (scan job ở lại làm lịch sử);
   - zone cuối của account cũ dưới apex thì domain của account cũ bị đặt lại bằng chứng (như gỡ zone, ADR-0055).
4. **Ở lại account cũ**: sự kiện, scan, finding, incident, phiên bản cấu hình, nhật ký (OQ-94). Phiên bản cấu hình mới ghi theo account
   của zone lúc ghi, nên account đích bắt đầu lịch sử mới. Rule áp cho mọi zone của account cũ thôi áp, của account đích bắt đầu áp.
5. Không qua kiểm soát thay đổi (như gỡ zone): cả hai bên đều là admin và mọi bước có audit (`zone.transferred`).

## Phương án đã cân nhắc

| Phương án | Nhận xét |
|---|---|
| **Mã chuyển dùng một lần (chọn)** | Bên chuyển không cần biết account đích; quen thuộc (mã chuyển tên miền); không cần entity mới |
| Bên chuyển chọn account đích, bên nhận duyệt trong hộp thư | Khách không thấy account khác; cần entity "lời mời" mới có scope ở cả hai account |
| Operator chuyển hộ | Không có xác nhận của cả hai owner (BR-57) |
| Copy bằng chứng sang account đích | Account đích được cả apex (mọi zone sau này), nhiều hơn một zone được đồng ý |
| Giữ khoá origin | Bên bán vẫn biết khoá; BR-57 yêu cầu xoá |

## Hệ quả

- Origin đang kiểm header `X-Waf-Origin-Auth` sẽ từ chối traffic sau khi chuyển cho tới khi chủ mới tạo khoá mới (hoặc tắt kiểm ở
  origin): portal nói rõ trước khi tạo mã.
- Account đích chưa xác minh apex phải xác minh lại; zone vẫn được bảo vệ, quét lỗ hổng chờ tới khi xác minh xong.
- Migration `0016_zone_transfer` chỉ thêm cột.
