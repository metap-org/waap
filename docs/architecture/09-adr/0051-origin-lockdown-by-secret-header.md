# ADR-0051: Khoá origin bằng header bí mật theo zone, dải IP edge là cách phụ

- Trạng thái: **Chấp nhận** (2026-12-17)
- Liên quan: [ADR-0045](0045-short-lived-node-certs-and-reenroll.md) (Origin CA, mTLS edge → origin),
  [thiết kế 08-khoa-origin](../../delivery/management/08-khoa-origin.md), UC-30, UC-31, OB11, F2.2.6, F3.9.2

## Bối cảnh

WAF chỉ bảo vệ request đi qua edge. Ai biết địa chỉ origin thì gửi thẳng vào đó, bỏ qua mọi rule, DDoS policy và Under Attack.
Đặc tả OB11 nêu ba cách khoá: firewall chỉ nhận dải IP của edge, header bí mật, mTLS. Sản phẩm v1 không quản lý TLS, nhiều khách
dùng hosting chung hoặc load balancer đổi IP (KB1-A3, nhóm H3), và edge không bao giờ gọi management.

## Quyết định

1. **Cách chính là header bí mật theo zone.** Edge gắn `X-Waf-Origin-Auth: <bí mật>` vào mọi request tới origin của zone có khoá;
   origin từ chối request thiếu hoặc sai. Tên header cố định cho mọi zone.
2. **Edge luôn xoá header `X-Waf-Origin-Auth` client gửi tới**, zone có khoá hay không.
3. **Dải IP edge là cách phụ:** vận hành khai địa chỉ ra của edge trong cấu hình management, portal hướng dẫn kèm ngày đổi gần
   nhất. mTLS edge → origin (Origin CA của ADR-0045) để sau, khi có quản lý TLS.
4. **Bí mật:** 32 byte ngẫu nhiên, management sinh, chỉ hiện một lần. Lưu trên `waf.zones`, chỉ vai trò `control_plane` đọc được
   (kể cả admin không đọc lại được); portal hiện 4 ký tự cuối. Control biên dịch nó vào rule-set (schema 5) trong Redis.
5. **Đổi khoá hai bước** (tạo khoá mới, khách cho origin nhận cả hai, rồi kích hoạt), đi qua kiểm soát thay đổi của account. Bí mật
   không bao giờ nằm trong change request hay audit; nó được sinh lúc phát hành.
6. **Kiểm lộ origin** chạy từ management, không qua edge: request không header phải bị từ chối, request có header phải được trả lời.
   Kết quả lưu trên zone (`locked`, `exposed`); người dùng ghi nhận "bỏ qua" được, kèm lý do bắt buộc (`skipped`).
7. **Hoàn tất onboarding** khi DNS không còn bản ghi A/AAAA trỏ thẳng origin và origin đã `locked` hoặc `skipped`. Điều kiện này
   không chặn kích hoạt hay bảo vệ zone.

## Phương án đã cân nhắc

| Phương án | Nhận xét |
|---|---|
| **Header bí mật (chọn)** | Chạy với load balancer đổi IP và hosting chung, chỉ cần sửa cấu hình web server. Bí mật lộ thì phải đổi; kiểm ở tầng HTTP, không chặn được flood TCP |
| Chỉ dải IP edge | Chặn sớm ở firewall, nhưng cần quyền firewall, danh sách IP ổn định, và dải IP của edge có thể dùng chung giữa các khách |
| mTLS edge → origin | Chặt nhất, nhưng cần PKI cho origin và quản lý TLS, nằm ngoài v1 |
| Khách tự đặt tên header | Linh hoạt hơn, thêm một chỗ cấu hình sai; edge phải xoá nhiều tên header khác nhau |
| Bí mật đọc lại được trong portal | Tiện khi cấu hình lại origin, nhưng ai đọc được zone cũng đọc được bí mật |
| Bí mật trong `secrets.Manager` của metap | Tách khỏi bảng zone, nhưng control chỉ đọc qua REST nên vẫn cần một đường đọc riêng; không giảm số chỗ lộ |
| Chặn kích hoạt zone tới khi khoá origin | Khách chưa khoá được (không có quyền firewall) thì mất luôn bảo vệ |

## Hệ quả

- Rule-set lên schema 5 (`originAuth`); triển khai edge trước control, như mọi lần đổi schema.
- Redis chứa bí mật dạng rõ, cùng mức tin với phần còn lại của cấu hình edge (chỉ mạng nội bộ tới được, ADR-0047).
- Cần field-level policy chặn đọc `originSecret` với mọi vai trò trừ `control_plane`, và một test quyền trên Postgres thật.
- Khách vẫn phải tự cấu hình origin; sản phẩm chỉ kiểm được kết quả từ ngoài vào, không thấy traffic đi thẳng vào origin.
- Kế hoạch 4 PR ở [08-khoa-origin](../../delivery/management/08-khoa-origin.md) mục 7.
