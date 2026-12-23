# ADR-0056: TLS của zone: origin theo rule-set, chế độ TLS tới origin, HSTS, luôn dùng HTTPS

- Trạng thái: **Chấp nhận** (2026-12-23)
- Liên quan: UC-25 (phần TLS), UC-24, F2.2.2, F2.3.4, [thiết kế 13-tls](../../delivery/management/13-tls.md), ADR-0054

## Bối cảnh

Edge chỉ nghe HTTP (TLS kết thúc ở lớp phía trước). Management lưu giao thức, cổng, host header của origin và `testOrigin` dùng
chúng, nhưng control không đưa chúng vào rule-set: edge gọi `http://<originAddress>`, nên zone khai `https` đi http rõ hoặc lỗi 502.
Hai bên còn lệch mặc định khi giao thức trống. Đặc tả F2.3.4 muốn chế độ TLS tới origin, HSTS, TLS tối thiểu và cipher; quản lý
chứng chỉ nằm ngoài v1.

## Quyết định

1. **Origin trong rule-set** (schema 8): `{scheme, host, port, hostHeader, tlsMode}`, ghép bằng một hàm dùng chung với `testOrigin`.
   `originAddress` có scheme sẵn giữ nguyên nghĩa; giao thức trống là `http` ở cả hai nơi. Zone đang khai `https` từ đây được gọi bằng
   https thật.
2. **Chế độ TLS tới origin** `originTlsMode`: `strict` (mặc định với `https`, kiểm chứng chỉ theo host header hoặc, khi trống, hostname khách truy cập (origin thường là IP, không có chứng chỉ cho IP), cũng
   là SNI) hoặc `noVerify` (mã hoá, không kiểm), `noVerify` bắt buộc có lý do `originTlsNote`.
3. **Giao thức của khách** lấy từ `X-Forwarded-Proto` chỉ khi đến từ `TRUSTED_PROXIES`, ngoài ra là `http`; edge gửi origin giao thức
   thật thay cho `http` cố định.
4. **HSTS** (`hstsMaxAge` 0 đến 2 năm, `hstsIncludeSubdomains`, `hstsPreload` cần includeSubdomains và ít nhất 1 năm), mặc định tắt,
   chỉ gửi trên request HTTPS, ghi đè header của origin.
5. **Luôn dùng HTTPS** (`httpsRedirect`), mặc định tắt: 301 trước khi đánh giá rule, trừ đường sức khoẻ của edge và trang báo chặn nhầm.
6. Các trường trên thuộc `ZoneTrafficSettings` (kiểm soát thay đổi).
7. **Ngoài v1**: cấp, gia hạn, tải lên chứng chỉ; phiên bản TLS tối thiểu và cipher phía khách.
8. Triển khai: edge trước control (edge đọc được schema 7 và 8).

## Phương án đã cân nhắc

| Phương án | Nhận xét |
|---|---|
| **Đưa origin đầy đủ vào rule-set (chọn)** | Một nguồn sự thật; kiểm origin và traffic thật như nhau |
| Control ghép sẵn một URL vào `originAddress` | Mất host header và chế độ kiểm; edge không phân biệt được |
| Giao thức trống mặc định `https` | Đúng hướng an toàn nhưng làm hỏng ngay mọi zone http đang chạy |
| Thêm chế độ "Flexible" (khách HTTPS, origin http) riêng | Trùng với `originProtocol: http`; một tên nói ít hơn điều nó làm |
| Tin `X-Forwarded-Proto` từ mọi nguồn | Client tự khai HTTPS, nhận HSTS hoặc tránh chuyển hướng tuỳ ý |
| Làm luôn TLS phía khách và chứng chỉ | Cần edge kết thúc TLS, ACME, secret store cho khoá: ngoài v1 |

## Hệ quả

- Zone khai `https` với origin chứng chỉ tự ký sẽ lỗi sau khi triển khai cho tới khi chọn `noVerify`: ghi chú triển khai phải nêu,
  portal hiện lỗi kiểm origin trước.
- Rule-set schema 8; golden `contracts/ruleset/` cập nhật.
