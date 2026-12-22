# Bật chặn theo bậc: thiết kế (2026-12-22)

**Trạng thái: đã chốt 2026-12-22** — chủ dự án giao tự chọn; Q1 đến Q5 theo đề xuất, ghi ở
[ADR-0053](../../architecture/09-adr/0053-staged-enforcement-per-rule.md).

Use case: UC-29 (bật chặn theo bậc). Đặc tả: OB9, OB10, cổng OG3 trong
[01-onboarding](../../requirements/03-business-analysis/01-onboarding.md), OQ-17 (đã duyệt: 7 ngày và 10.000 request; zone ít
traffic hơn thì cảnh báo nhưng vẫn cho bật), OQ-4 (không tự bật), KB4-D2 (chuyển một rule sang log-only là một cách tuning).

## 1. Vấn đề

Đặc tả muốn khách để zone ở log-only một thời gian có số liệu, xem rule nào sẽ chặn những gì, rồi bật chặn **từng bậc**: rule đáng tin
trước, rule dễ chặn nhầm sau. Mỗi bậc là một change request (duyệt 4-eyes nếu account bật), rollback một bấm. Hiện portal chỉ có một
công tắc `monitor`/`enforce` cho cả zone.

## 2. Hiện trạng

- `waf.zones.protectionMode` (`monitor` | `enforce`) là cài đặt traffic, đổi nó đi qua kiểm soát thay đổi. Preset tạo zone ở `monitor`.
- Edge (`ruleset.CompiledZone.Enforcing`): zone không `enforce` thì **mọi** quyết định hạ về log, **kể cả DDoS policy và IP list**.
  Đặc tả ghi ngược lại: DDoS L7 và lọc sớm (access list) chặn từ request đầu tiên, không chờ log-only. Under Attack đã đúng (chạy cả khi
  `monitor`).
- Event ghi hành động **lẽ ra** xảy ra (`action`), không ghi request đó có thực sự bị chặn không. Vì thế chưa tách được "đã chặn" với
  "sẽ chặn", là thứ báo cáo log-only cần.
- Edge không báo tổng số request của zone, nên chưa đếm được "10.000 request thật" của OQ-17. Chỉ có event (request khớp một rule).
- Managed ruleset (nhóm SQLi, RCE, scanner) nằm ngoài v1: rule hiện có là rule của khách (`ruleType` `waf` hoặc `rateLimit`), DDoS
  policy và IP list.

## 3. Quyết định đề xuất

| # | Chủ đề | Đề xuất | Lý do |
|---|---|---|---|
| D1 | Đơn vị của một bậc | **Từng firewall rule**: trường mới `mode` (`enforce` mặc định, `logOnly`). Một bậc là một change request đổi một tập rule sang `enforce`. Chưa có "nhóm theo loại tấn công" vì chưa có managed ruleset; portal gợi ý thứ tự theo số liệu (mục D6) | KB4-D2 đã coi "chuyển một rule sang log-only" là thao tác thường; đơn vị nhỏ nhất cũng gộp được thành bậc lớn |
| D2 | `protectionMode` của zone | Giữ, nghĩa là **công tắc tổng cho rule của khách**: `monitor` thì mọi firewall rule chỉ log; `enforce` thì `mode` của từng rule quyết định. Không đổi ở preset hay onboarding | Một nút "dừng chặn tất cả" vẫn cần khi chặn nhầm hàng loạt; không phải sửa mọi rule |
| D3 | DDoS policy, IP list | **Luôn chặn khi zone `active`**, kể cả `monitor` (đổi hành vi hiện tại, đúng đặc tả). Rule của khách vẫn theo D2 | Đặc tả mục "hai thứ không chờ log-only"; khách onboard lúc đang bị tấn công cần nó |
| D4 | Bật chặn bậc đầu | Thao tác "Bật chặn" của portal soạn **một** change request: `protectionMode` → `enforce`, và các rule khách **không** chọn → `logOnly`. Không có kiểm soát thay đổi thì áp ngay (như rollback) | Một bước nguyên tử: không có khoảnh khắc mọi rule cùng chặn |
| D5 | Event | Event thêm `enforced` (bool): hành động có thật sự áp lên request không. `action` giữ nghĩa cũ (lẽ ra). a-api thêm cột, management đọc thêm trường, lọc được | Báo cáo log-only cần "sẽ chặn"; dashboard hiện "đã chặn" phải không tính request chỉ được log |
| D6 | Báo cáo log-only (OB9) | Action `enforcementReadiness` trên zone trả: số ngày zone (hoặc rule) đã ở log-only, và với mỗi rule đang log-only: số request sẽ chặn trong 7 ngày, số địa chỉ khác nhau, path khớp nhiều nhất, số báo cáo chặn nhầm trỏ tới rule đó (qua Ray ID). Rule "nghi chặn nhầm": có báo cáo chặn nhầm đang mở, hoặc hơn một nửa số lần khớp dồn vào một path | Các dấu hiệu khác của đặc tả (người đã đăng nhập, điểm bot) chưa có dữ liệu |
| D7 | Cổng OG3 | **Cảnh báo, không chặn** (OQ-17, OQ-4): portal hiện "chưa đủ số liệu" khi zone ở log-only dưới 7 ngày hoặc chưa đủ request; vẫn cho bật. Ngày bắt đầu log-only lưu trên zone (`monitorSince`) và trên rule (`logOnlySince`), do server ghi khi đổi chế độ | Đúng quyết định đã duyệt |
| D8 | Đếm request (10.000) | Báo cáo trạng thái của edge (UC-47) thêm số request mỗi zone kể từ lần báo trước; control cộng dồn theo ngày vào a-api. Đến khi có, OG3 chỉ xét số ngày | Edge đã báo control 30 giây một lần; thêm một con số không đổi đường đi |
| D9 | Rollback | Không cần gì mới: rollback về phiên bản cấu hình khôi phục `mode` của rule và `protectionMode` | Phiên bản cấu hình đã giữ mọi trường của rule |
| D10 | Nhắc hằng tuần (OG3) | Lượt quét định kỳ gửi một thông báo mỗi tuần cho zone còn ở `monitor` hoặc còn rule `logOnly` quá 7 ngày, qua kênh của alert policy loại mới `enforcementPending` | Cùng cơ chế alert policy vừa có loại `rolloutStalled` |

## 4. Dữ liệu

- `waf.firewall_rules.mode` (`enforce` | `logOnly`, trống là `enforce`), `logOnlySince` (datetime, server ghi). `mode` là một trường
  của rule nên đổi nó đi qua kiểm soát thay đổi như mọi sửa rule.
- `waf.zones.monitorSince` (datetime, server ghi khi zone chuyển sang `monitor`, xoá khi sang `enforce`).
- Rule-set **schema 6**: `CompiledRule.logOnly`. Edge: rule của khách được áp khi zone `enforce` và rule không `logOnly`; DDoS policy và
  IP list được áp khi zone `active`.
- Event: `enforced` (edge → control → a-api, migration a-api `0003`; read model management thêm trường và bộ lọc).

## 5. Luồng

```
zone mới (preset, monitor) -> edge log mọi rule của khách, DDoS và IP list chặn ngay
portal: báo cáo log-only (enforcementReadiness) -> chọn rule bật chặn bậc đầu
  -> một change request: protectionMode=enforce + rule không chọn -> logOnly
bậc sau: change request đổi thêm rule -> enforce
chặn nhầm: rule -> logOnly (tuning), hoặc zone -> monitor (dừng tất cả), hoặc rollback phiên bản
```

## 6. Kiểm thử

- **Edge:** bảng quyết định: zone `monitor`/`enforce` × rule `enforce`/`logOnly` × DDoS/IP list; `enforced` trong event; golden
  schema 6.
- **Control:** biên dịch `logOnly`; ingest giữ `enforced`.
- **a-api:** cột và bộ lọc `enforced`.
- **Management:** server ghi `monitorSince`/`logOnlySince`, client không ghi được; `enforcementReadiness` trên số liệu giả; thao tác bật
  chặn ra đúng một change request (hoặc áp ngay khi không có kiểm soát thay đổi); integration trên Postgres.
- **Portal:** typecheck, lint; chủ dự án kiểm trên trình duyệt.

## 7. Kế hoạch PR

1. **Edge và control:** schema 6 (`logOnly`), DDoS và IP list chặn cả khi `monitor`, event có `enforced`. Triển khai edge trước.
2. **a-api và đường ingest:** cột `enforced` (migration), control chuyển tiếp, read model management.
3. **Management:** `mode`/`logOnlySince` trên rule, `monitorSince` trên zone (migration), `enforcementReadiness`, thao tác bật chặn một
   bước.
4. **Portal:** báo cáo log-only và trình "Bật chặn" trên zone, nhãn log-only và công tắc chế độ trên từng rule, dashboard tách "đã chặn".
5. **Sau:** đếm request ở edge (D8), nhắc hằng tuần (D10).

## 8. Tiến độ

- **PR 1, xong:** rule-set schema 6 ở cả control và edge (`CompiledRule.logOnly`, golden đã cập nhật). Edge
  (`evaluate.Decision.EffectiveAction`): zone không `active` thì không áp gì; DDoS policy và IP list áp ngay cả khi `monitor`; firewall
  rule chỉ áp khi zone `enforce` và rule không `logOnly`. Event có `enforced`; control chuyển tiếp nó (a-api bỏ qua trường lạ cho tới
  PR 2). Control đọc `mode` của rule (`model.FieldRuleMode`); management chưa có trường này (PR 3) nên mọi rule vẫn `enforce`.
  **Thứ tự triển khai:** edge trước control. **Thay đổi hành vi:** zone đang `monitor` có DDoS policy hoặc blacklist hành động chặn sẽ
  bắt đầu chặn ngay khi edge mới chạy.
- **PR 2, xong:** a-api có cột `enforced Nullable(Bool)` (migration `a-api/migrations/0003_enforced`, chạy `migrate up` trước khi
  triển khai a-api mới); event cũ và edge chưa nâng cấp để trống (không khớp lọc `true` lẫn `false`). Lọc và gộp nhóm theo
  `enforced` so sánh dạng chữ (`"true"`/`"false"`). Read model `waf.security_events` có trường `enforced` (boolean, lọc được).
- **PR 3 chia đôi.** **3a, xong:** `waf.firewall_rules.mode` (trống là `enforce`) và `logOnlySince`, `waf.zones.monitorSince`
  (migration `0010_staged_enforcement`). Hai trường ngày do server ghi (`guard.StampMonitorSince`/`StampLogOnlySince`): giá trị
  client gửi bị bỏ, đặt `now` khi chuyển sang `monitor`/`logOnly`, xoá khi rời nó; áp cho tạo, sửa, transition, change request và
  rollback (cùng đi qua service). Rollback so rule bỏ qua `logOnlySince` và coi `mode` `enforce` bằng trống, nên phiên bản cũ
  (chưa có `mode`) không sinh thao tác thừa. Preset thêm rule vào zone đang `enforce` thì rule là `logOnly`. Zone `monitor` có từ
  trước chưa có `monitorSince` (không đoán ngày). **3b, xong:** package `zones/enforcement`.
  - `enforcementReadiness` (đọc, `Requires: read`): mọi firewall rule của zone; với rule đang bị giữ lại (zone `monitor` hoặc rule
    `logOnly`): số ngày bị giữ (từ ngày sớm nhất đã biết, không trước ngày tạo rule; không biết thì trống và tính là chưa đủ), số request
    sẽ chặn/thách thức trong 7 ngày (event `enforced=false` của rule đó), số địa chỉ khác nhau (tối đa 500, quá thì ghi "ít nhất"),
    path khớp nhiều nhất và tỉ lệ, số báo cáo chặn nhầm đang mở trỏ tới rule qua Ray ID. Nghi chặn nhầm: có báo cáo mở, hoặc hơn nửa số
    lần dồn vào một path **khi có ít nhất 10 lần** (ít hơn thì chưa nói được gì; ngưỡng này là lựa chọn khi viết mã, đặc tả không nêu).
    Đọc event với quyền của người gọi: không có quyền xem dữ liệu request thì bỏ địa chỉ và path (`requestDataHidden`); không đọc được
    báo cáo thì không đếm (`reportsHidden`). `enoughData` chỉ là cảnh báo (OG3).
  - `enableEnforcement` (`Requires: update`, input `{"enforce": [ruleId...]}`): một change với `protectionMode=enforce`, rule được chọn
    sang `enforce`, mọi rule khác của zone sang `logOnly`; rule đã đúng chế độ không sinh thao tác. Không có kiểm soát thay đổi thì
    áp ngay, có thì thành bản nháp change request (như rollback). Dùng cho bậc đầu và cả các bậc sau (input là tập rule chặn mong muốn).
- **PR 4, xong (portal, chưa kiểm trên trình duyệt):** thẻ "Bật chặn theo bậc" trên tab tổng quan zone (`ZoneEnforcement`): chế độ
  zone và số ngày giám sát, báo cáo log-only (bảng rule: chế độ, số ngày bị giữ, lẽ ra đã chặn trong 7 ngày, địa chỉ, path nhiều
  nhất, báo cáo chặn nhầm, dấu hiệu nghi), chọn rule chặn (gợi ý sẵn: rule đang `enforce` và không bị nghi) rồi bật trong một lần
  (`enableEnforcement`). Bảng firewall rule có cột chế độ và nút chuyển chặn/chỉ ghi log (đi qua change request khi cần).
  Dashboard, Analytics và tổng quan zone: "Đã chặn" trừ phần chỉ ghi log (`enforced=false`), phần đó hiện ở dòng gợi ý; event từ edge
  cũ (không có `enforced`) vẫn tính là đã chặn.
- **PR 5a (D8, đường dữ liệu), xong:** edge đếm request thật của mỗi zone (`status.Counter`, không tính request của máy quét) và
  gửi kèm báo cáo trạng thái (`requests`); báo cáo không tới được thì số đếm dồn sang lần sau. Control giữ node như cũ (không lưu
  số đếm vào Redis) rồi cộng số đếm vào ngày hiện tại ở a-api (`POST /v1/zone-requests/ingest`, cả lô hoặc không gì); a-api từ chối
  thì control trả 503 và edge gửi lại, giữ node trước nên không cộng hai lần. a-api: bảng `zone_requests` (SummingMergeTree theo
  `(zone_id, day)`, migration `0004`, TTL như event), đọc `GET /v1/zone-requests?zoneId=&since=YYYY-MM-DD` bằng read token trong
  phạm vi zone của nó. **Thứ tự triển khai:** a-api (`migrate up`) trước control; edge bất kỳ lúc nào.
- **PR 5b (D8, management và portal), xong:** `enforcementReadiness` có `requests` (số request zone phục vụ trong 7 ngày, đọc từ a-api
  bằng read token chỉ cho zone đó, `analytics.ZoneTraffic`) và `minRequests` (10.000); `enoughData` đòi thêm đủ request khi biết số.
  Không đọc được số (a-api chưa migrate, không kết nối) thì để trống và cảnh báo chỉ xét số ngày; báo cáo không lỗi. Portal hiện số
  request cạnh báo cáo.
- **PR 6 (D10), xong:** alert policy loại mới `enforcementPending` ("Còn chỉ ghi log"). Lượt quét đánh giá alert (sweep, 60 giây) tìm
  zone đang `active` đã giám sát quá 7 ngày (`monitorSince`; zone giám sát từ trước khi có ngày này thì tính từ lúc tạo zone) hoặc có
  rule `logOnly` quá 7 ngày (`logOnlySince`), và gửi qua kênh của policy mỗi zone một lần mỗi 7 ngày (nội dung: zone, đang giám sát
  hay không, số rule chỉ ghi log, từ ngày nào). Đọc đủ mọi trang zone và rule. Ngưỡng và cửa sổ của policy không dùng cho loại này.
  Không cần migration (cột `kind` là text). Portal: chọn loại ở trang Alerting.

## 9. Câu hỏi đã chốt (đều theo đề xuất)

- **Q1.** Đơn vị một bậc là từng rule, chưa có nhóm theo loại tấn công (D1)? **Đề xuất: có.**
- **Q2.** Giữ `protectionMode` làm công tắc tổng cho rule của khách (D2)? **Đề xuất: có.** Cách khác là bỏ nó và chỉ dùng `mode` từng
  rule, nhưng mất nút "dừng chặn tất cả".
- **Q3.** Đổi hành vi: DDoS policy và IP list chặn cả khi zone `monitor` (D3)? **Đề xuất: có**, đúng đặc tả; zone đang `monitor` có
  DDoS policy hành động `block` sẽ bắt đầu chặn sau khi triển khai.
- **Q4.** Rule mới tạo mặc định `enforce` (D1)? **Đề xuất: có**: rule SOC thêm lúc bị tấn công phải chặn ngay; rule từ preset được tạo
  `logOnly` khi zone đã `enforce`.
- **Q5.** Đếm request ở edge (D8) và nhắc hằng tuần (D10) để sau bốn PR đầu? **Đề xuất: có.**
