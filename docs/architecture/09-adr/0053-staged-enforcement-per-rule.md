# ADR-0053: Bật chặn theo bậc bằng chế độ của từng rule; DDoS và IP list không chờ log-only

- Trạng thái: **Chấp nhận** (2026-12-22)
- Liên quan: UC-29, OB9, OB10, OG3, OQ-17, OQ-4, KB4-D2,
  [thiết kế 09-bat-chan-theo-bac](../../delivery/management/09-bat-chan-theo-bac.md), [ADR-0052](0052-request-data-permission.md)

## Bối cảnh

Đặc tả muốn khách để zone ở log-only một thời gian có số liệu rồi bật chặn từng bậc, mỗi bậc một change request. Hiện chỉ có một công
tắc `monitor`/`enforce` cho cả zone, và ở `monitor` edge hạ cả DDoS policy lẫn IP list về log, trái với đặc tả ("chống DDoS L7 và lọc
sớm chạy từ request đầu tiên"). Event cũng không ghi hành động có thật sự áp lên request không. Managed ruleset (nhóm theo loại tấn
công) nằm ngoài v1.

## Quyết định

1. **Đơn vị một bậc là từng firewall rule**: trường `mode` (`enforce` mặc định, `logOnly`). Một bậc là một change request đổi một tập
   rule sang `enforce`. Chưa có nhóm theo loại tấn công.
2. **`protectionMode` của zone là công tắc tổng cho rule của khách**: `monitor` thì mọi firewall rule chỉ log; `enforce` thì `mode` của
   từng rule quyết định.
3. **DDoS policy và IP list luôn được áp khi zone `active`**, kể cả `monitor`. Đây là thay đổi hành vi: zone đang `monitor` có DDoS
   policy `block` sẽ bắt đầu chặn sau khi triển khai.
4. **Rule mới mặc định `enforce`** (rule thêm lúc bị tấn công phải chặn ngay); rule từ preset được tạo `logOnly` khi zone đã `enforce`.
5. **Bật chặn bậc đầu là một change request**: zone sang `enforce` cùng với các rule khách không chọn sang `logOnly`; không có kiểm
   soát thay đổi thì áp ngay, nguyên tử.
6. **Event có `enforced`**: hành động có thật sự áp lên request không; `action` giữ nghĩa "lẽ ra".
7. **Cổng OG3 chỉ cảnh báo** (7 ngày và 10.000 request, OQ-17; không tự bật, OQ-4). Ngày bắt đầu log-only do server ghi (`monitorSince`
   trên zone, `logOnlySince` trên rule).
8. **Để sau bốn PR đầu**: đếm tổng request ở edge (đến khi có, OG3 chỉ xét số ngày) và nhắc hằng tuần.

## Phương án đã cân nhắc

| Phương án | Nhận xét |
|---|---|
| **Chế độ từng rule, zone là công tắc tổng (chọn)** | Đơn vị nhỏ nhất gộp được thành bậc lớn; còn nút "dừng chặn tất cả" khi chặn nhầm hàng loạt |
| Chỉ chế độ từng rule, bỏ `protectionMode` | Ít khái niệm hơn, nhưng dừng chặn cả zone phải sửa từng rule |
| Nhóm theo `ruleType` (`waf`, `rateLimit`) | Quá thô: một nhóm gồm cả rule đáng tin lẫn rule dễ chặn nhầm |
| Nhóm theo loại tấn công (SQLi, RCE, scanner) | Cần managed ruleset, nằm ngoài v1 |
| Giữ DDoS và IP list theo `monitor` | Trái đặc tả; khách onboard lúc đang bị tấn công không được bảo vệ |
| Rule mới mặc định `logOnly` | An toàn hơn trước chặn nhầm, nhưng rule khẩn thêm lúc bị tấn công không có tác dụng |

## Hệ quả

- Rule-set lên schema 6 (`CompiledRule.logOnly`): triển khai edge trước control.
- a-api thêm cột `enforced` (migration); dashboard "đã chặn" chỉ tính event `enforced`.
- Rollback về phiên bản cấu hình khôi phục cả `mode` của rule và `protectionMode`, không cần gì mới.
- Kế hoạch PR ở [09-bat-chan-theo-bac](../../delivery/management/09-bat-chan-theo-bac.md) mục 7.
