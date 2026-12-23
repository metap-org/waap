# Nguồn IP client khi zone đứng sau CDN của khách: thiết kế (2026-12-22)

**Trạng thái: đã chốt 2026-12-22** — chủ dự án giao tự chọn; Q1 đến Q5 theo đề xuất, ghi ở
[ADR-0054](../../architecture/09-adr/0054-client-ip-behind-customer-cdn.md).

Use case: UC-25 (phần nguồn IP client). Đặc tả: F2.2.5, F3.1.4, FR-2-07, FR-3-14, BR-31 trong
[02-requirements](../../requirements/02-requirements.md), mục "IP thật sau CDN" của
[13-configuration-surface](../../requirements/03-business-analysis/13-configuration-surface.md), Client IP resolver trong
[01-l7](../../architecture/05-building-blocks/08-components/01-l7.md), phương án B của
[ADR-0035](../../architecture/09-adr/0035-cdn-and-dns-strategy.md). Phần TLS của UC-25 (TLS tối thiểu, HSTS, TLS tới origin) nằm
ngoài v1 (quản lý TLS và chứng chỉ được loại khỏi v1), không thuộc thiết kế này.

## 1. Vấn đề

Có khách đặt CDN riêng (Cloudflare, Fastly, CloudFront...) trước edge: client → CDN của khách → edge → origin. Khi đó mọi request
đến edge từ vài trăm địa chỉ của CDN. Edge lấy địa chỉ kết nối làm IP client, nên:

- rate limit và DDoS budget tính theo IP gom mọi người dùng vào vài địa chỉ CDN: một người tấn công làm cả nghìn người bị chặn;
- IP list, rule theo IP hay quốc gia, "cho IP qua" từ báo cáo chặn nhầm áp lên địa chỉ CDN, không lên người dùng;
- event, incident, báo cáo log-only ghi địa chỉ CDN, nên correlate theo IP vô nghĩa;
- origin nhận `X-Forwarded-For` là địa chỉ CDN.

CDN có ghi IP thật vào một header (`CF-Connecting-IP`, `Fastly-Client-IP`, `X-Forwarded-For`...), nhưng ai cũng gửi được header
đó. Chỉ tin header khi kết nối đến từ dải địa chỉ của chính CDN ấy (BR-31).

## 2. Hiện trạng

- `e-edge/clientip` tin `CLIENT_IP_HEADER` từ `TRUSTED_PROXIES`, **cho cả node**: đó là proxy hay load balancer của chính hạ tầng
  edge, không phải CDN của từng khách. Không có cấu hình theo zone.
- Edge tìm zone (theo Host) trước khi giải IP client (`cmd/waf-edge/main.go`), nên giải theo zone không đổi thứ tự xử lý.
- Proxy đặt (không nối thêm) `X-Forwarded-For` = IP client đã giải khi gửi tới origin.
- Rule-set là schema 6 (`contracts/ruleset/`). Cài đặt traffic của zone (`guard.ZoneTrafficSettings`) đi qua kiểm soát thay đổi,
  rollback khôi phục chúng.
- ADR-0035 (phương án B) ghi "từ chối traffic không đến từ CDN đó"; BR-31 ghi "nếu không, edge dùng IP TCP". Hai chỗ chưa khớp
  (câu Q4).

## 3. Quyết định đề xuất

| # | Chủ đề | Đề xuất | Lý do |
|---|---|---|---|
| D1 | Dữ liệu trên zone | `clientIpSource` (`direct` mặc định, `cdn`), `cdnProvider` (`cloudflare`, `fastly`, `cloudfront`, `custom`), `clientIpHeader` (trống thì lấy theo nhà cung cấp), `trustedRanges` (JSON, danh sách CIDR khách tự khai, cộng thêm vào dải của nhà cung cấp), `cdnOnly` (bool, mặc định `false`) | Đúng FR-2-07; một zone một CDN là đủ cho v1 |
| D2 | Dải của nhà cung cấp | Danh sách preset (tên, header mặc định, dải CIDR, ngày cập nhật) là **cấu hình của vận hành** trong management (`cdn_presets`, file mặc định ship kèm `m-deploy/config/cdn-presets.yaml` với dải đã công bố). Zone chỉ lưu tên. Control lấy preset từ management và mở rộng lúc biên dịch | Dải CDN đổi theo thời gian: sửa một file, mọi zone nhận ở lần resync kế (tối đa 1 phút), không phải sửa từng zone |
| D3 | Akamai và CDN khác | Không có preset: dải Akamai (Site Shield) riêng theo từng khách. Dùng `custom` và khai dải | Đặc tả (01-l7) có nhắc Akamai, nhưng dải không công khai |
| D4 | Cách edge giải IP | Bước 1 như hiện nay: giải qua proxy của hạ tầng edge (`TRUSTED_PROXIES`) ra địa chỉ đã kết nối vào edge. Bước 2, nếu zone là `cdn` và địa chỉ đó thuộc dải tin cậy của zone: header là `X-Forwarded-For` thì đọc từ phải sang, bỏ qua mọi địa chỉ thuộc dải tin cậy (của node và của zone), lấy địa chỉ đầu tiên không thuộc dải; header khác thì nhận khi có đúng một giá trị và là một IP hợp lệ. Còn lại dùng địa chỉ của bước 1 | Đúng FR-3-14, BR-31; giữ đúng quy tắc của `clientip` hiện có (header gửi hai lần thì không tin) |
| D5 | Request không đến từ CDN | `cdnOnly=false`: dùng địa chỉ kết nối (BR-31). `cdnOnly=true`: edge trả 403 kèm Ray ID, ghi event `triggeredBy=cdnOnly`, không chuyển tới origin. Mặc định tắt; portal gợi ý bật khi đã thấy traffic đi qua CDN | Khớp cả BR-31 lẫn ADR-0035. Bật mặc định thì khai thiếu dải là sập site |
| D6 | Kiểm lúc lưu | Header: tên header hợp lệ (ký tự token, tối đa 64), không phải `Host`, `Cookie`, `Authorization`, header hop-by-hop. Dải: CIDR hoặc IP hợp lệ, tối đa 200 mục, phải là địa chỉ công khai (không private, loopback, link-local), không rộng hơn /8 (IPv4) hay /16 (IPv6). `cdn` mà `custom` không có dải nào: từ chối. Sai định dạng: 422 chỉ rõ mục sai (UC-25) | Dải quá rộng hay dải riêng biến header thành thứ ai cũng giả được |
| D7 | Kiểm soát thay đổi, rollback | Năm trường thêm vào `guard.ZoneTrafficSettings`: đổi chúng là đổi cách tính IP của mọi rule, nên đi qua change request khi account bật, và rollback khôi phục | Như các cài đặt traffic khác |
| D8 | Rule-set | **Schema 7**: `CompiledZone.clientIp` (`header`, `trusted` là danh sách CIDR đã gộp preset và dải khách, `cdnOnly`). Edge parse CIDR một lần khi nạp snapshot, không parse theo request. Triển khai edge trước control, như schema 5 và 6 | Đường request không đọc Redis và không cấp phát thêm cho zone không dùng CDN |
| D9 | Kiểm trên portal | Thẻ "Nguồn IP client" ở tab tổng quan zone (chọn trực tiếp hay sau CDN, nhà cung cấp, header, dải thêm, `cdnOnly`). Action `clientIpCheck` (đọc) cho biết trong 24 giờ qua bao nhiêu event có địa chỉ nằm trong dải CDN đã khai: nhiều nghĩa là header chưa được đọc (khai sai header hay thiếu dải) | Lỗi cấu hình ở đây im lặng: rule vẫn chạy, chỉ sai người |
| D10 | Origin | Không đổi: origin vẫn nhận `X-Forwarded-For` = IP client đã giải. Portal nhắc ứng dụng đọc IP từ header này (CB6) | Origin không cần biết có CDN phía trước |

## 4. Dữ liệu

- `waf.zones`: `clientIpSource` (enum), `cdnProvider` (enum), `clientIpHeader` (string), `trustedRanges` (JSON), `cdnOnly` (bool).
  Migration management mới.
- Cấu hình vận hành: `cdn_presets` (YAML, mỗi preset: `name`, `header`, `ranges`, `updatedAt`), đọc khi management khởi động.
  Action `cdnPresets` (entity scope trên `waf.zones`, `Requires: read`) cho portal và control.
- Rule-set **schema 7**: `CompiledZone.clientIp` (`header`, `trusted`, `cdnOnly`); trống với zone `direct`.
- Event: `triggeredBy` thêm `cdnOnly` (a-api và read model management chỉ thêm giá trị enum, không thêm cột).

## 5. Luồng

```
portal: zone -> "sau CDN" -> chọn Cloudflare (hoặc custom + dải) -> lưu (change request nếu account bật)
control: đọc zone + preset của management -> gộp dải -> rule-set schema 7 -> Redis
edge: zone theo Host -> địa chỉ đã kết nối (qua proxy của edge) -> thuộc dải của zone?
        có: đọc header của zone -> IP client
        không: cdnOnly ? 403 : địa chỉ kết nối là IP client
      -> IP list, rule, rate limit, DDoS, event, X-Forwarded-For tới origin đều dùng IP này
portal: clientIpCheck -> "N% event 24 giờ qua vẫn mang địa chỉ CDN" -> sửa header hoặc dải
```

## 6. Kiểm thử

- **Edge:** bảng giải IP: zone `direct`; `cdn` với header đơn và `X-Forwarded-For`; địa chỉ kết nối trong và ngoài dải; header
  giả từ ngoài dải; header gửi hai lần; chuỗi `X-Forwarded-For` có địa chỉ giả ở đầu; kết hợp proxy của node; `cdnOnly` trả 403 và
  ghi event; golden schema 7.
- **Control:** gộp preset và dải khách; preset không biết thì không biên dịch dải đó và ghi log; golden.
- **Management:** kiểm lúc lưu (D6, từng lỗi 422); năm trường là cài đặt traffic (change request, rollback); action `cdnPresets`,
  `clientIpCheck`; nạp file preset.
- **Portal:** typecheck, lint; chủ dự án kiểm trên trình duyệt.

## 7. Kế hoạch PR

1. **Edge:** schema 7, giải IP theo zone, `cdnOnly`. Triển khai edge trước.
2. **Management và control:** trường của zone (migration), kiểm lúc lưu, cài đặt traffic, preset vận hành và action `cdnPresets`,
   control gộp dải và biên dịch.
3. **Portal và kiểm:** thẻ "Nguồn IP client", action `clientIpCheck`, nhắc CB6.

## 8. Tiến độ

- **PR 1, xong:** rule-set schema 7 ở control và edge (`CompiledZone.clientIp`: `header`, `trusted`, `cdnOnly`; golden đã cập nhật).
  Edge parse dải một lần khi nạp (`ClientIPSource.Prepare`; dải hỏng thì giữ rule-set cũ của zone), giải IP hai bước
  (`clientip.Resolver.OfZone`), từ chối request không qua CDN khi `cdnOnly` (403 kèm Ray ID, event `triggeredBy=cdnOnly`, không
  có form báo chặn nhầm, không tính vào số request của zone). Form báo chặn nhầm kiểm token với cùng IP đã giải theo zone. a-api và
  read model management nhận `triggeredBy=cdnOnly`. Control chưa điền `clientIp` (PR 2), nên chưa zone nào đổi hành vi.
  **Thứ tự triển khai:** a-api, edge, rồi control.
- **PR 2, xong:** `waf.zones` có `clientIpSource`, `cdnProvider`, `clientIpHeader`, `trustedRanges`, `cdnOnly` (migration
  `0011_client_ip_source`), cả năm là cài đặt traffic (kiểm soát thay đổi, rollback; danh sách dải so sánh theo giá trị nên lưu lại
  form không đổi gì không bị coi là thay đổi). Kiểm lúc ghi (`zones/rules/clientip.go`, `zone/clientip.go`): header hợp lệ và không
  nhạy cảm; dải là CIDR công khai, không chồng lên dải riêng hay dải đặc biệt, không rộng hơn /8 hoặc /16, tối đa 200; sau CDN thì cần
  nhà cung cấp, header (của zone hoặc preset) và ít nhất một dải (của preset hoặc của zone). Kiểm trên giá trị sau khi ghi (gộp giá
  trị đã lưu), áp cho tạo, sửa, transition và change request. Preset là cấu hình vận hành (`zones/cdn`, `cdn_presets_file` /
  `CDN_PRESETS_FILE`, file `m-deploy/config/cdn-presets.yaml`); file hỏng thì management không khởi động. Action `cdnPresets`
  (entity scope, `Requires: read`). Control đọc preset mỗi lần đọc phần chung (`ReadGlobal`; đọc lỗi thì lượt đó dừng, rule-set cũ giữ
  nguyên) và điền `clientIp` (`compile.ClientIP`: header của zone hoặc preset, dải preset gộp dải zone; thiếu header hay dải thì biên
  dịch như truy cập trực tiếp và ghi log).
  **Dải của preset trong file ship đang để trống**: session này không truy cập được trang công bố của Cloudflare, Fastly, CloudFront.
  Vận hành chép dải từ nguồn ghi trong file trước khi khách chọn nhà cung cấp; tới lúc đó zone phải tự khai dải.
- **PR 3, xong (portal chưa kiểm trên trình duyệt):** action `clientIpCheck` (record scope, `Requires: read`, `zones/cdn/check.go`):
  trong 24 giờ qua, đọc 500 địa chỉ nhiều event nhất của zone, đếm event có địa chỉ thuộc dải CDN (preset gộp dải zone); từ 50% trở
  lên là `headerNotRead` (ngưỡng chọn khi viết mã, đặc tả không nêu), ít hơn là `ok`, không có event là `noEvents`, không có quyền
  xem dữ liệu request là `unknown`, zone truy cập trực tiếp là `direct`. Portal: thẻ "Nguồn IP client" ở tab tổng quan zone (trực
  tiếp hay sau CDN, nhà cung cấp từ `cdnPresets` kèm cảnh báo khi vận hành chưa có dải, header, dải thêm, `cdnOnly` kèm lời nhắc chỉ
  bật sau khi kiểm), nút "Kiểm 24 giờ qua", lời nhắc origin đọc IP từ `X-Forwarded-For` (CB6). Lưu đi qua change request khi
  account bật kiểm soát thay đổi.

## 9. Câu hỏi đã chốt (đều theo đề xuất)

- **Q1.** Dải của nhà cung cấp là cấu hình vận hành trong management, control lấy qua management (D2)? **Đề xuất: có.** Cách khác:
  nhúng sẵn trong mã control (đổi dải phải phát hành lại control), hoặc khách tự khai hết (dễ thiếu dải).
- **Q2.** Preset v1 gồm Cloudflare, Fastly, CloudFront; Akamai và còn lại dùng `custom` (D3)? **Đề xuất: có.**
- **Q3.** Từ chối dải không công khai và dải rộng hơn /8 (IPv4) hay /16 (IPv6) (D6)? **Đề xuất: có.**
- **Q4.** Request không đến từ CDN: mặc định dùng địa chỉ kết nối (BR-31), thêm công tắc `cdnOnly` để từ chối như ADR-0035, mặc
  định tắt (D5)? **Đề xuất: có.** Cách khác: luôn từ chối (đúng ADR-0035 nhưng khai thiếu dải là sập site), hoặc không có công tắc
  (bỏ ý của ADR-0035).
- **Q5.** Thêm action `clientIpCheck` để phát hiện cấu hình sai (D9)? **Đề xuất: có**, trong PR 3.
