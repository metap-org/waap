# Khoá origin: thiết kế (2026-12-17)

**Trạng thái: đã chốt 2026-12-17** — chủ dự án giao tự chọn; Q1 đến Q5 theo đề xuất, ghi ở
[ADR-0051](../../architecture/09-adr/0051-origin-lockdown-by-secret-header.md).

Use case: UC-30 (khoá origin), UC-31 (hoàn tất onboarding). Đặc tả: OB11, OB12 trong
[01-onboarding](../../requirements/03-business-analysis/01-onboarding.md), F2.2.6 (`origin_exposure`), F3.9.2.

## 1. Vấn đề

WAF chỉ bảo vệ được request đi qua edge. Ai biết địa chỉ origin (lịch sử DNS, bản ghi A cũ, header lộ ra) thì gửi thẳng vào
origin, bỏ qua mọi rule, DDoS policy và Under Attack. Hiện portal không nói gì về chuyện này: onboarding xong khi zone có bảo vệ và
DNS trỏ về edge.

## 2. Hiện trạng

- `testOrigin` (management) gửi một request tới origin và lưu `originReachable`, `originCheckedAt`. Request đi từ management,
  không qua edge.
- Edge chuyển request tới origin (`e-edge/proxy`), xoá header `X-Waf-Scanner`, không thêm header nào chứng minh request đi qua edge.
- Kiểm định tuyến DNS (`verifyDns`, `dnsRoutingStatus`) chỉ để biết, không chặn bước nào.
- Rule-set gửi xuống edge là schema 4 (`contracts/ruleset/`).

## 3. Quyết định đề xuất

| # | Chủ đề | Đề xuất | Lý do |
|---|---|---|---|
| D1 | Cách khoá | Hai cách, khách chọn: **(a) header bí mật** — edge gắn `X-Waf-Origin-Auth: <bí mật của zone>` vào mọi request tới origin, origin từ chối request thiếu hoặc sai; **(b) dải IP edge** — origin chỉ nhận kết nối từ địa chỉ ra của edge. mTLS tới origin để sau (TLS nằm ngoài v1) | (a) chạy được cả khi origin là load balancer đổi IP hoặc hosting dùng chung (KB1-A3), chỉ cần sửa cấu hình web server. (b) chặn sớm hơn (ở firewall) nhưng cần quyền firewall và danh sách IP ổn định |
| D2 | Bí mật | Mỗi zone một bí mật ngẫu nhiên 32 byte (base64url). Management tạo khi người dùng bấm "Tạo khoá origin". Chỉ hiện **một lần** lúc tạo, sau đó portal chỉ hiện 4 ký tự cuối | Giống API key: hiện lại được nghĩa là ai đọc được zone cũng đọc được bí mật |
| D3 | Lưu bí mật | Trường `originSecret` trên `waf.zones`. Chỉ vai trò `control_plane` đọc được trường này (field-level policy của metap, chặn đọc với mọi vai trò khác, kể cả admin). Control biên dịch nó vào rule-set; edge đọc từ Redis như mọi cấu hình khác | Edge không gọi management (quy tắc cố định). Redis đã chứa toàn bộ cấu hình edge và chỉ mạng nội bộ tới được |
| D4 | Đổi bí mật | Hai bước, không làm sập origin: "Tạo khoá mới" sinh `originSecretNext` (hiện một lần); khách thêm nó vào cấu hình origin (origin nhận cả cũ lẫn mới); "Kích hoạt khoá mới" chuyển edge sang khoá mới và xoá khoá cũ. Edge luôn gửi đúng một header | Origin của khách là nơi duy nhất chấp nhận được hai khoá cùng lúc; edge gửi hai thì vô nghĩa |
| D5 | Edge | Gắn header khi zone có `originSecret`. **Luôn xoá** header cùng tên mà client gửi tới (như `X-Waf-Scanner`), có bí mật hay không. Rule-set schema 5 thêm trường `originAuth` | Không xoá thì client tự gắn header và đi vòng qua chính cơ chế này khi origin tin header |
| D6 | Kiểm lộ origin (`origin_exposure`) | Action `checkOriginLock` trên zone, chạy từ management (không phải edge): (1) gửi request **không** header tới origin: bị từ chối (403/401, đóng kết nối, timeout) là đã khoá; trả lời như bình thường là còn lộ. (2) Khi dùng header: gửi request **có** header, phải trả lời bình thường, nếu không thì origin khoá luôn cả edge. Lưu `originLock` = `locked`/`exposed` và `originLockCheckedAt` | Đúng OB11: thử từ một điểm không thuộc edge. Bước (2) bắt lỗi cấu hình làm sập website |
| D7 | Ghi nhận "bỏ qua" | Người dùng chọn "Bỏ qua khoá origin" kèm lý do bắt buộc; lưu `originLock = skipped`, có trong audit. Mở lại được bất cứ lúc nào | UC-30 yêu cầu ghi nhận "đã khoá" hoặc "bỏ qua" |
| D8 | Hoàn tất onboarding (UC-31) | Bước cuối của onboarding chỉ "hoàn tất" khi: DNS của hostname không còn bản ghi A hoặc AAAA trỏ thẳng địa chỉ origin (đọc từ `verifyDns`), và `originLock` là `locked` hoặc `skipped`. Còn họ IP trỏ origin thì cảnh báo đỏ, không hoàn tất. Không chặn bảo vệ: zone vẫn `active` và vẫn bảo vệ, chỉ cờ onboarding chưa xong | Đúng UC-31. Chặn kích hoạt zone thì khách mất bảo vệ vì một bước họ chưa làm được |
| D9 | Dải IP edge | Danh sách địa chỉ ra của edge do vận hành khai trong cấu hình management (`edge.egress_addresses`), portal hiện ở hướng dẫn cách (b) kèm ngày đổi gần nhất. Không có thì portal chỉ hướng dẫn cách (a) | Sản phẩm không tự biết node edge ra internet bằng IP nào (NAT, cloud) |
| D10 | Hướng dẫn | Portal có đoạn cấu hình mẫu cho nginx, Apache và một load balancer (kiểm header), kèm nhắc: chỉ khoá khi traffic đi thẳng origin đã về gần 0 (KB1-L9), và IP origin cũ có thể đã lộ qua lịch sử DNS, nên cân nhắc đổi IP origin | OB11, "lỗi thường gặp" |

## 4. Dữ liệu

`waf.zones` thêm (migration `0007`; cập nhật 2026-12-17 khi làm PR 2: hai ô khoá thay cho `originSecret`/`originSecretNext`):

- `originKeyA`, `originKeyB`: hai ô khoá. Chỉ vai trò `control_plane` đọc được (`guard.HideOriginKeys` bọc ngoài cùng chuỗi guard,
  nên List, Get, GetMany, `?expand=`, kết quả ghi và export đều không có khoá). Client không ghi được; chỉ action `newOriginKey` ghi.
  Audit che hai trường này (`RedactedFields`).
- `originKeyAHint`, `originKeyBHint`: 4 ký tự cuối của từng khoá, đọc như mọi trường khác, client không đổi được.
- `originKeySlot`: `a` | `b` | trống, ô mà edge gửi. Là một **cài đặt traffic** (`guard.ZoneTrafficSettings`), nên account bật
  `review`/`fourEyes` thì đổi nó phải qua change request; change request chỉ chứa chữ `a`/`b`, không bao giờ chứa khoá. Không chọn
  được ô trống. Rollback về phiên bản cấu hình không khôi phục trường này (ô đó có thể đã giữ khoá khác).
- PR 3 thêm: `originLock` (`exposed` | `locked` | `skipped`, trống là chưa kiểm), `originLockCheckedAt`, `originLockNote`.

Đổi khoá (D4) theo hai ô: `newOriginKey` ghi khoá mới vào ô edge **không** gửi và trả khoá đúng một lần; khách cho origin nhận khoá
mới; rồi đổi `originKeySlot` sang ô đó. Lần đổi sau, khoá mới lại vào ô còn lại. Gỡ khoá là xoá `originKeySlot`.

## 5. Luồng

```
portal: Tạo khoá origin -> hiện bí mật một lần + cấu hình mẫu
khách: cấu hình origin từ chối request thiếu header
management -> outbox -> control: rule-set schema 5 có originAuth -> Redis -> edge gắn header
portal: Kiểm khoá origin (checkOriginLock) -> locked | exposed
onboarding: DNS không còn trỏ origin + locked/skipped -> hoàn tất
```

## 6. Kiểm thử

- **Edge:** header được gắn khi có bí mật, header client gửi luôn bị xoá; test hợp đồng rule-set schema 5 (golden ở
  `contracts/ruleset/`).
- **Control:** biên dịch `originAuth`; zone không có bí mật thì không có trường.
- **Management:** chỉ `control_plane` đọc được `originSecret` (test quyền trên Postgres thật); `checkOriginLock` với origin giả
  trả 403 không header / 200 có header, trả 200 cả hai, và từ chối cả hai; bỏ qua cần lý do; đổi khoá hai bước.
- **Portal:** typecheck, lint; chủ dự án kiểm trên trình duyệt.

## 7. Kế hoạch PR

1. **Edge trước:** xoá header `X-Waf-Origin-Auth` của client, đọc schema 5 và gắn header khi có. Edge mới đọc được cả schema 4,
   còn edge cũ từ chối schema 5, nên triển khai edge trước control.
2. **Management và control:** trường, migration, quyền đọc, action tạo, đổi, kích hoạt khoá; control biên dịch `originAuth`.
3. **Kiểm lộ và bỏ qua:** `checkOriginLock`, "bỏ qua" kèm lý do, cấu hình `edge.egress_addresses`.
4. **Portal:** bước "Khoá origin" trong onboarding và tab Tổng quan (hướng dẫn hai cách, cấu hình mẫu, kết quả kiểm), điều kiện
   hoàn tất onboarding (D8).

## 8. Tiến độ

- **PR 1, xong:** rule-set schema 5 ở cả control và edge (trường `originAuth`, golden trong `contracts/ruleset/` đã cập nhật).
  Edge (`e-edge/proxy`) luôn xoá `X-Waf-Origin-Auth` client gửi tới và gắn bí mật của zone khi có. Control chưa điền trường này
  (PR 2), nên chưa zone nào có khoá. **Thứ tự triển khai:** edge trước; control mới ghi schema 5, edge cũ giữ cấu hình cũ cho tới
  khi được nâng cấp.
- **PR 2, xong:** trường và migration `0007` (mục 4), `guard.HideOriginKeys`, chặn ghi khoá, kiểm ô được chọn có khoá, action
  `newOriginKey` (Requires `update`), `originKeySlot` là cài đặt traffic dưới kiểm soát thay đổi, rollback bỏ qua nó, export đọc
  qua lớp ẩn khoá. Control đọc khoá của ô đang chọn vào `originAuth`; phiên bản cấu hình không giữ khoá (bị xoá khỏi bản chụp nguồn
  và khỏi bản biên dịch được lưu). Còn lộ qua: payload sự kiện bản ghi trong outbox và RabbitMQ (mạng nội bộ, cùng mức tin với
  Redis).
- **PR 3, xong:** trường `originLock` (`exposed` | `locked` | `edgeRefused` | `skipped`), `originLockCheckedAt`, `originLockNote`
  (migration `0008`; client không ghi được). Thêm giá trị `edgeRefused` so với D6: origin từ chối cả khoá của edge, tức website đã
  sập sau edge.
  - `checkOriginLock` (`Requires: update`): từ management gửi một request không khoá; được trả lời (kể cả 404, chỉ 401/403 hay
    không trả lời mới tính là từ chối) thì `exposed`. Bị từ chối và zone có khoá đang dùng thì gửi thêm một request kèm khoá: được
    trả lời thì `locked`, không thì `edgeRefused`. Zone chưa có khoá (khoá theo dải IP) mà bị từ chối thì `locked`. Kết quả trả về
    kèm hai câu trả lời của origin.
  - `skipOriginLock` (`Requires: update`, `{note}` bắt buộc, tối đa 500 ký tự): `skipped` kèm lý do; lần kiểm sau ghi đè.
  - `originLockGuide` (entity, `Requires: read`): tên header và `edge.egress_addresses`/`edge.egress_changed_at`
    (`EDGE_EGRESS_ADDRESSES`, `EDGE_EGRESS_CHANGED_AT`) để hướng dẫn cách (b).
  - Giới hạn: kiểm chỉ đúng khi management không nằm trong dải địa chỉ origin cho phép (ở môi trường dev chạy chung máy thì kết quả
    có thể là `exposed` dù origin đã khoá theo IP).
- **PR 4, xong:** thẻ "Khoá origin" ở tab Tổng quan của zone (`m-web/src/components/ZoneOriginLock.tsx`): trạng thái và lần kiểm
  gần nhất, hai ô khoá (4 ký tự cuối, ô đang dùng), "Tạo khoá mới" (hiện khoá một lần kèm cấu hình mẫu nginx và Apache), "Dùng khoá
  này" / "Gỡ khoá" (đổi `originKeySlot`, thành change request khi account bật kiểm soát), "Kiểm khoá origin", "Bỏ qua" kèm lý do, lời
  khuyên KB1-L9 và đổi địa chỉ origin, và dải IP edge khi vận hành có khai. Bước Kích hoạt của onboarding thêm mục "Origin đã khoá"
  (lời khuyên, không chặn kích hoạt). Danh sách zone hiện "Hoàn tất thiết lập" cho zone đang chạy mà chưa xong UC-31: chưa trỏ DNS
  về edge (`dnsRoutingStatus` khác `routed`, gần đúng với "không còn bản ghi A/AAAA trỏ origin"), hoặc origin chưa `locked`/`skipped`.
  Chưa kiểm trên trình duyệt.

## 9. Câu hỏi đã chốt (đều theo đề xuất)

- **Q1.** Khoá bằng header bí mật là cách chính, dải IP là cách phụ, để mTLS sau (D1)? **Đề xuất: có.**
- **Q2.** Bí mật hiện một lần, lưu trên zone và chỉ `control_plane` đọc được, kể cả admin không đọc lại được (D2, D3)? **Đề xuất:
  có.** Cách khác là lưu trong kho secret của metap (`secrets.Manager`), nhưng control chỉ đọc qua REST nên vẫn cần một đường đọc
  riêng cho nó.
- **Q3.** Đổi khoá đi qua kiểm soát thay đổi (mục 4)? **Đề xuất: có**, vì sai khoá là sập website.
- **Q4.** Onboarding chỉ hoàn tất khi đã khoá hoặc ghi nhận bỏ qua, nhưng không chặn kích hoạt hay bảo vệ (D8)? **Đề xuất: có.**
- **Q5.** Tên header `X-Waf-Origin-Auth` cố định cho mọi zone (D5)? **Đề xuất: có.** Cho khách đặt tên riêng thì linh hoạt hơn
  nhưng thêm một chỗ cấu hình sai.
