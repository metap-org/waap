# ADR-0055: Gỡ zone bằng trạng thái `removed`, giải phóng hostname và domain, khôi phục 30 ngày

- Trạng thái: **Chấp nhận** (2026-12-23)
- Liên quan: UC-33, F2.4.3, FR-2-13, BR-16, KB7-A2, KB7-A5, [thiết kế 11-go-zone](../../delivery/management/11-go-zone.md)

## Bối cảnh

Chỉ có xoá zone, bị chặn khi zone còn scan job hay incident, và xoá thì mất cấu hình. Zone còn tồn tại thì giữ hostname (unique).
Domain theo apex dùng chung giữa các account. Đặc tả muốn gỡ giải phóng domain và hostname ngay, giữ cấu hình 30 ngày để khôi phục,
huỷ thay đổi đang chờ.

## Quyết định

1. **Trạng thái `removed`** (`removedAt`), action `remove` (`Requires: delete`) từ `pending`, `active`, `paused`, `suspended`; không đi
   qua kiểm soát thay đổi.
2. **Hostname giải phóng ngay**: chuyển sang `removedHostname`, `hostname` thành `<zoneId>.removed.invalid`. Không đổi index của metap.
3. **Gỡ zone cuối cùng của một apex** đặt domain về `unverified` với token mới.
4. **Change request `draft`/`pendingReview` của zone bị huỷ** khi gỡ.
5. **Edge trả "unknown host"** cho zone đã gỡ (control không xuất bản); portal cảnh báo trước khi gỡ nếu DNS còn trỏ về edge.
6. **Khôi phục** (`restore`, `Requires: update`) trong 30 ngày, về `pending`; 409 nếu hostname đã có zone khác; tính hạn mức.
7. **Sau 30 ngày** lượt quét xoá mềm zone cùng firewall rule, DDoS policy, IP list; scan, incident, phiên bản cấu hình, audit giữ lại.
8. Zone đã gỡ không tính hạn mức, không sửa được, rule của nó không ghi được.

## Phương án đã cân nhắc

| Phương án | Nhận xét |
|---|---|
| **Đổi hostname sang `.invalid`, giữ bản gốc (chọn)** | Không đổi metap; edge không bao giờ phục vụ tên đó |
| Index unique bỏ qua zone `removed` | Phải thêm điều kiện unique tuỳ biến vào metap |
| Chuyển tiếp không bảo vệ sau khi gỡ | Mở origin cho mọi request mà khách không biết |
| Khôi phục về trạng thái trước khi gỡ | Domain có thể đã bị đặt lại; kích hoạt lại qua cổng cũ là an toàn |
| Xoá cứng sau 30 ngày | Mất lịch sử scan, incident, phiên bản cấu hình của account |
