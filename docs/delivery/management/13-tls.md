# TLS của zone: thiết kế (2026-12-23)

**Trạng thái: đã chốt 2026-12-23** — chủ dự án để tự chọn; Q1 đến Q4 theo đề xuất, ghi ở
[ADR-0056](../../architecture/09-adr/0056-zone-tls-settings.md).

Use case: UC-25, phần TLS (phần nguồn IP client đã xong: [10-nguon-ip-client](10-nguon-ip-client.md), ADR-0054). Đặc tả: F2.3.4
(TLS tối thiểu, cipher, HSTS, chế độ TLS tới origin), F2.2.2 (origin: giao thức, cổng, SNI, header host), F2.3.1 đến F2.3.3 (cấp cert
ACME, gia hạn, cert riêng) trong [01-functional-decomposition](../../requirements/01-functional-decomposition.md).

CLAUDE.md xếp "quản lý TLS và chứng chỉ" ngoài v1 ("không phải không bao giờ"). Thiết kế này tách UC-25 TLS thành phần làm được
không cần chứng chỉ (sửa một lỗi có thật, thêm HSTS và chế độ TLS tới origin) và phần cần chứng chỉ (để ngoài v1 như cũ).

## 1. Vấn đề

1. **Edge bỏ qua cách khách khai origin (lỗi).** Management lưu `originProtocol`, `originPort`, `originHostHeader` (UC-24, "Có") và
   `testOrigin` dùng đúng chúng. Nhưng control không đưa chúng vào rule-set: edge chỉ có `originAddress` và gọi `http://` khi địa chỉ
   không ghi scheme. Zone khai `https`, cổng 443, host header `origin.example.com` thì kiểm origin đạt, còn traffic thật đi `http`
   tới cổng 80 của địa chỉ: hoặc lỗi 502, hoặc **gửi dữ liệu khách dạng rõ** qua mạng tới origin. Hai bên còn lệch mặc định:
   giao thức trống thì `netcheck.ProbeOrigin` dùng `https`, edge dùng `http`.
2. **Chưa có chế độ TLS tới origin.** Gọi `https` thì Go kiểm chứng chỉ origin theo tên host; origin dùng chứng chỉ tự ký (phổ biến
   sau CDN, hoặc origin nội bộ) không phục vụ được, và không có cách nói "mã hoá nhưng không kiểm".
3. **Chưa có HSTS, chưa có "luôn dùng HTTPS".** Edge không biết request tới bằng HTTPS hay HTTP (nó chỉ nghe HTTP; TLS kết thúc ở
   lớp phía trước) và luôn gửi `X-Forwarded-Proto: http` cho origin, kể cả khi khách truy cập bằng HTTPS.
4. **TLS phía khách (cert, phiên bản tối thiểu, cipher):** edge không kết thúc TLS. Phần này cần cấp và lưu chứng chỉ (F2.3.1 đến
   F2.3.3, khoá ở secret store), ngoài v1.

## 2. Hiện trạng

- `e-edge`: chỉ HTTP ("TLS termination is expected in front", `cmd/waf-edge/main.go`); `proxy.originURL` thêm `http://` cho địa
  chỉ trần; `Host` gửi origin là hostname khách truy cập; `X-Forwarded-Proto` luôn `http`. Edge tin header từ `TRUSTED_PROXIES`
  (đã có cho `CLIENT_IP_HEADER`).
- `c-config-distributor/compile`: rule-set zone có `originAddress`, không có giao thức, cổng, host header. Schema rule-set 7.
- Management: `originProtocol` (`http`/`https`), `originPort`, `originHostHeader` thuộc `ZoneTrafficSettings` (dưới kiểm soát thay
  đổi); `netcheck.ProbeOrigin` dùng chúng.

## 3. Quyết định đề xuất

| # | Chủ đề | Đề xuất | Lý do |
|---|---|---|---|
| D1 | Origin trong rule-set | Control biên dịch `origin`: `{scheme, host, port, hostHeader, tlsMode}` từ các trường đã có, theo cùng cách `netcheck.ProbeOrigin` đang ghép (một hàm dùng chung trong `model` hoặc `zones/rules`, để kiểm origin và traffic thật không lệch nhau). `originAddress` có scheme sẵn vẫn được hiểu như cũ; giao thức trống theo một mặc định duy nhất (Q2). Rule-set schema 8 | Sửa lỗi 1; một nguồn sự thật cho "origin là gì" |
| D2 | Chế độ TLS tới origin | Trường zone `originTlsMode`: `strict` (mặc định khi `https`: kiểm chứng chỉ theo `originHostHeader`, hoặc hostname khách truy cập nếu trống, làm SNI; sửa khi làm PR 1), `noVerify` (mã hoá, không kiểm: chứng chỉ tự ký). Với `http` thì không áp dụng. Không có chế độ "TLS phía khách, http tới origin" riêng: đó là `originProtocol: http` | Như Full / Full (strict) của các WAAP; tên nói đúng điều nó làm |
| D3 | `noVerify` có điều kiện | Chọn `noVerify` cần ghi lý do (`originTlsNote`), portal cảnh báo "kẻ đứng giữa mạng tới origin đọc được traffic" | Hạ an toàn có chủ ý, có dấu vết |
| D4 | Biết request tới bằng HTTPS | Edge đọc `X-Forwarded-Proto` chỉ từ `TRUSTED_PROXIES` (như IP client); ngoài đó coi là `http`. Edge gửi origin đúng giao thức khách đã dùng (thay cho `http` cố định) | HSTS và chuyển hướng cần biết; origin cũng cần biết |
| D5 | HSTS | Trường zone `hsts`: `{maxAge, includeSubdomains, preload}`, mặc định tắt. Edge thêm `Strict-Transport-Security` vào response **chỉ khi request tới bằng HTTPS** (RFC 6797), ghi đè header origin đã gửi. `maxAge` từ 0 (gỡ) tới 2 năm; `preload` cần `includeSubdomains` và `maxAge` ít nhất 1 năm | Đúng chuẩn; bật nhầm HSTS khó gỡ nên mặc định tắt |
| D6 | Luôn dùng HTTPS | Trường zone `httpsRedirect` (mặc định tắt): request tới bằng HTTP được trả 301 sang `https://` cùng host và path, trước khi đánh giá rule. Không áp cho đường kiểm sức khoẻ của edge và trang báo chặn nhầm | Thường đi kèm HSTS |
| D7 | Kiểm soát thay đổi | `originTlsMode`, `hsts`, `httpsRedirect` vào `ZoneTrafficSettings` | Cùng loại với giao thức origin |
| D8 | Ngoài v1 (giữ nguyên) | Cert ACME, gia hạn, cert riêng, phiên bản TLS tối thiểu, cipher phía khách: cần edge kết thúc TLS và quản lý khoá; ghi lại trong 00-plan, không làm | Đúng phạm vi v1 |

## 4. Dữ liệu

- `waf.zones`: `originTlsMode` (enum `strict`, `noVerify`), `originTlsNote` (string), `hstsMaxAge` (int), `hstsIncludeSubdomains`
  (bool), `hstsPreload` (bool), `httpsRedirect` (bool). Migration management mới.
- Rule-set schema 8: zone thêm `origin` (D1) và `https` `{hsts, redirect}`; golden trong `contracts/ruleset/` cập nhật. Thứ tự
  triển khai như các lần trước: edge trước control (edge mới đọc được schema 7 và 8).

## 5. Luồng

```
visitor --HTTPS--> lớp TLS phía trước (X-Forwarded-Proto: https) --HTTP--> edge
  edge: proto từ proxy tin cậy; httpsRedirect và request http -> 301
        đánh giá rule như cũ
        gọi origin theo rule-set: https://origin:443, SNI = hostHeader, kiểm cert (strict) hoặc không (noVerify)
        X-Forwarded-Proto gửi origin = proto thật
  response: thêm Strict-Transport-Security nếu request là HTTPS và zone bật HSTS
```

## 6. Kiểm thử

- **Control:** origin biên dịch từ giao thức, cổng, host header; địa chỉ có scheme sẵn giữ nguyên; golden schema 8.
- **Edge:** gọi origin `https` với chứng chỉ hợp lệ, tự ký (`strict` từ chối, `noVerify` đi qua), SNI đúng; `X-Forwarded-Proto`
  từ proxy không tin cậy bị bỏ qua; HSTS chỉ trên HTTPS; chuyển hướng 301 và các đường không chuyển hướng; đọc được rule-set 7.
- **Management:** kiểm giá trị (preload cần includeSubdomains và maxAge, `noVerify` cần lý do), kiểm soát thay đổi, `testOrigin` dùng
  cùng hàm ghép origin.
- **Portal:** typecheck, lint; chủ dự án kiểm trên trình duyệt.

## 7. Kế hoạch PR

1. **Edge:** schema 8, origin theo rule-set (scheme, cổng, SNI, chế độ kiểm), proto từ proxy tin cậy, HSTS, chuyển hướng. Đọc được
   schema 7.
2. **Management + control:** trường, migration, kiểm giá trị, kiểm soát thay đổi, hàm ghép origin dùng chung, control biên dịch.
   PR này sửa lỗi 1 ngay khi triển khai (cùng edge của PR 1).
3. **Portal:** thẻ "TLS" ở tab Tổng quan: chế độ TLS tới origin (kèm cảnh báo, lý do), HSTS, luôn dùng HTTPS.

## 8. Tiến độ

**PR 1 (edge) xong:**

- Rule-set schema 8 ở cả hai phía (`CompiledZone.origin`: `scheme`, `host`, `port`, `hostHeader`, `tlsMode`; `CompiledZone.https`:
  `redirect`, `hsts`), golden cập nhật. Control đã ghi `schemaVersion` 8 nhưng chưa điền hai trường mới (PR 2). Edge đọc được 7 và 8:
  thiếu `origin` thì đi `originAddress` như cũ.
- `proxy`: `Upstream` (gốc URL, Host header, bỏ kiểm cert) và `Hop` (IP, hostname, giao thức của khách, khoá origin). Host header
  trống là hostname khách truy cập (như trước); qua https đó cũng là tên kiểm chứng chỉ và SNI (origin là IP không có chứng chỉ
  cho IP, nên không lấy host origin như bản thiết kế ghi lúc đầu; D2 và ADR-0056 đã sửa; `testOrigin` theo ở PR 2). Mỗi cặp (tên, chế độ kiểm) một client
  riêng, kết nối mở cho tên này không dùng lại cho tên khác. TLS 1.2 trở lên tới origin.
- `clientip.Resolver.Proto`: `https` khi request đến qua TLS hoặc proxy tin cậy ghi `X-Forwarded-Proto: https`; còn lại `http`.
  Edge gửi origin giao thức thật thay cho `http` cố định.
- HSTS đặt trên mọi response HTTPS của zone (cả trang của edge), thay header của origin. Chuyển hướng 301 sau phần máy quét và
  `cdnOnly`, trước khi đánh giá rule; đường sức khoẻ và báo chặn nhầm đi trước nên không bị chuyển.

**PR 2 (management + control) xong:**

- `model.ParseOrigin`: một cách đọc origin (giao thức, rồi scheme gõ trong địa chỉ, rồi `http`; cổng, rồi cổng gõ trong địa chỉ)
  cho cả `testOrigin`/`probeOrigin` và control. Giao thức trống nay là `http` ở cả hai nơi (trước đây kiểm origin dùng `https`).
- `waf.zones`: `originTlsMode` (`strict`, `noVerify`), `originTlsNote`, `hstsMaxAge`, `hstsIncludeSubdomains`, `hstsPreload`,
  `httpsRedirect` (migration `0013_zone_tls`); năm trường cài đặt vào `ZoneTrafficSettings` (lý do thì không).
- Kiểm giá trị (`zone/tls.go`, trên cài đặt zone sẽ có sau khi ghi): `noVerify` cần lý do; HSTS max-age số giây nguyên 0 đến 2 năm;
  includeSubdomains hay preload cần có max-age; preload cần includeSubdomains và ít nhất 1 năm.
- Kiểm origin với `noVerify` bỏ kiểm chứng chỉ như edge (đặt trên client `safehttp` vừa tạo; `probeOrigin` nhận `originTlsMode`).
- Control điền `origin` cho mọi zone đọc được địa chỉ (`compile.Origin`: `tlsMode` chỉ khi https) và `https` khi zone bật chuyển hướng
  hoặc có max-age (`compile.HTTPS`; trống là không HSTS, 0 là gửi `max-age=0` để gỡ).

**Ghi chú triển khai (PR 2):** sau khi control mới chạy, mọi zone được biên dịch lại một lần (nội dung rule-set đổi vì có `origin`).
Zone khai `https` từ đây được gọi bằng https thật, kiểm chứng chỉ theo host header hoặc hostname khách: origin chứng chỉ tự ký sẽ lỗi
502 cho tới khi chọn `noVerify`. Nên chạy `testOrigin` cho các zone `https` trước khi đưa control lên. Chạy `migrate up` (0013) trước
management mới.

**PR 3 (portal) xong** (chủ dự án kiểm trên trình duyệt): thẻ "TLS" ở tab Tổng quan (`components/ZoneTLS.tsx`): chế độ chứng
chỉ origin khi origin là HTTPS, cảnh báo và ô lý do cho `noVerify`; HSTS chọn thời hạn (tắt, gỡ bằng `max-age=0`, 5 phút đến 2 năm),
subdomain, preload (chỉ bật được khi đủ điều kiện); luôn dùng HTTPS. Lưu đi qua kiểm soát thay đổi như thẻ Nguồn IP client. Form
thêm zone ghi đúng mặc định mới: giao thức trống là HTTP.


## 9. Câu hỏi đã chốt (đều theo đề xuất)

- **Q1.** Làm phần không cần chứng chỉ (D1 đến D7) bây giờ, để phần cert, phiên bản tối thiểu, cipher ngoài v1 (D8)? **Đề xuất: có.**
- **Q2.** Sửa lỗi 1 bằng cách đưa giao thức, cổng, host header vào rule-set (D1)? Hành vi đổi cho zone đang khai `https`: edge gọi
  origin bằng `https` thật (đúng điều khách khai, `testOrigin` đã kiểm như vậy). **Đề xuất: có**, ghi rõ trong ghi chú triển khai. Giao thức trống: lấy `http` (như edge đang chạy, không
  làm hỏng zone nào đang phục vụ) và sửa `testOrigin` theo; zone muốn `https` thì khai rõ.
- **Q3.** Hai chế độ `strict` (mặc định) và `noVerify` có lý do bắt buộc (D2, D3)? **Đề xuất: có.**
- **Q4.** HSTS và "luôn dùng HTTPS" mặc định tắt, HSTS chỉ gửi trên HTTPS, proto chỉ tin từ `TRUSTED_PROXIES` (D4 đến D6)?
  **Đề xuất: có.**
