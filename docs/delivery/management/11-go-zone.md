# Gỡ zone: thiết kế (2026-12-23)

**Trạng thái: đã chốt 2026-12-23** — chủ dự án đồng ý các đề xuất; Q1 đến Q5 theo đề xuất, ghi ở
[ADR-0055](../../architecture/09-adr/0055-zone-removal.md).

Use case: UC-33 (gỡ zone). Đặc tả: F2.4.3, FR-2-13, BR-16 trong [02-requirements](../../requirements/02-requirements.md), mục A
của [07-offboarding](../../requirements/03-business-analysis/07-offboarding.md) (KB7-A1, KB7-A2, KB7-A5), vòng đời
`pending → verifying → active ↔ paused → removed` trong [01-onboarding](../../requirements/03-business-analysis/01-onboarding.md).

## 1. Vấn đề

UC-33: gỡ zone đưa zone sang `removed`, giải phóng domain và hostname ngay (BR-16), giữ cấu hình 30 ngày để khôi phục (KB7-A5:
gỡ nhầm), huỷ các thay đổi đang chờ. Hiện chỉ có xoá: `DELETE /api/waf.zones/{id}` bị chặn khi zone còn scan job hay incident, nên
zone đã dùng thật gần như không gỡ được; khi xoá được thì mất luôn cấu hình, không khôi phục được.

## 2. Hiện trạng

- Workflow zone: `pending`, `active`, `paused`, `suspended`; không có trạng thái cuối. Control chỉ xuất bản zone `active` hoặc
  `paused` (`compile.Publishable`), zone khác bị gỡ khỏi Redis và edge trả "unknown host".
- `waf.zones.hostname` là unique (index một phần `WHERE deleted = false`): zone còn tồn tại, ở trạng thái nào, vẫn giữ hostname.
- `waf.domains` theo apex, **dùng chung giữa các account** (không có `accountId`), unique theo `apexDomain`. Zone mới dưới một
  apex đã xác minh nhận luôn trạng thái "đã xác minh" (`zone.assignDomain`).
- Hạn mức zone mỗi account đếm mọi zone của account (`guard/quota.go`), kể cả zone đã ngừng dùng.
- Change request có `draft`, `pendingReview`, `published`, `rejected`, `cancelled`.
- Kiểm soát thay đổi không chặn xoá zone (cần quyền admin, có audit; doc 03).

## 3. Quyết định đề xuất

| # | Chủ đề | Đề xuất | Lý do |
|---|---|---|---|
| D1 | Trạng thái | Thêm `removed` và `removedAt` (server ghi). Action `remove` (record scope, `Requires: delete`) từ `pending`, `active`, `paused`, `suspended`. Không đi qua kiểm soát thay đổi, như xoá hiện nay | Quyền gỡ là của Owner, Admin (UC-33); có audit |
| D2 | Giải phóng hostname | Khi gỡ: chuyển hostname sang `removedHostname`, đặt `hostname` thành `<zoneId>.removed.invalid` (TLD `.invalid` theo RFC 2606, không bao giờ phân giải). Zone khác (account khác) tạo được zone cùng hostname ngay | Giữ index unique như cũ; không cần đổi metap |
| D3 | Giải phóng domain | Khi gỡ zone cuối cùng còn dùng một domain (không còn zone nào chưa gỡ dưới apex đó): domain về `unverified` với token mới. Người khai sau phải chứng minh lại | Tránh account sau "thừa hưởng" bằng chứng sở hữu của account trước |
| D4 | Thay đổi đang chờ | Gỡ huỷ mọi change request `draft`/`pendingReview` của zone (sang `cancelled`, ghi lý do "zone removed") trong cùng đơn vị công việc | Đúng luồng phụ của UC-33 |
| D5 | Edge khi DNS còn trỏ về | Control gỡ rule-set như mọi zone không xuất bản: edge trả trang "unknown host". Portal cảnh báo trước khi gỡ nếu `dnsRoutingStatus` là `routed`: "trỏ DNS về origin trước, nếu không site ngừng trả lời" | KB7-A2; chuyển tiếp không bảo vệ là mở origin cho cả thế giới mà khách không biết |
| D6 | Khôi phục | Action `restore` (record scope, `Requires: update`) trong 30 ngày sau `removedAt`: hostname về như cũ nếu chưa ai dùng (đã có zone khác thì 409), zone về `pending` (kích hoạt lại qua cổng cũ: domain đã xác minh, có cấu hình bảo vệ). Tính vào hạn mức như tạo mới | KB7-A5; về `pending` vì domain có thể đã bị D3 đặt lại |
| D7 | Sau 30 ngày | Lượt quét định kỳ xoá mềm zone `removed` quá 30 ngày cùng firewall rule, DDoS policy, IP list của nó. Scan job, finding, incident, phiên bản cấu hình, audit giữ làm lịch sử (event theo TTL của a-api) | BR-16 "dữ liệu giữ theo retention rồi xoá"; cấu hình là thứ gắn với zone, lịch sử là của account |
| D8 | Hạn mức | Zone `removed` không tính vào hạn mức zone của account | Gỡ để thêm zone khác là việc thường |
| D9 | Xoá trực tiếp | `DELETE` giữ như hiện nay (chặn khi còn scan job hay incident); portal dùng `remove`. Zone `removed` thì `DELETE` được ngay (dọn sớm) | Không phá cách dùng cũ; đường chính là gỡ |
| D10 | Thao tác trên zone đã gỡ | Zone `removed` không sửa được, không chạy action nào trừ `restore`; rule, DDoS policy, IP list của nó không thêm hay sửa được | Tránh cấu hình "ma" sửa được nhưng không chạy |

## 4. Dữ liệu

- `waf.zones`: `status` thêm `removed`; `removedAt` (datetime), `removedHostname` (string), server ghi. Migration management mới.
- Workflow: transition `remove` (từ bốn trạng thái) và `restore` (`removed → pending`) do action thực hiện; client không gọi transition
  trực tiếp (transition được chặn như `underAttackUntil`).

## 5. Luồng

```
portal: "Gỡ zone" -> cảnh báo nếu DNS còn trỏ về edge -> xác nhận
  -> remove: hostname -> removedHostname, hostname = <id>.removed.invalid, status removed, removedAt
             huỷ change request đang chờ; domain về unverified nếu là zone cuối của apex
  -> outbox -> control: không xuất bản -> edge: unknown host
trong 30 ngày: restore -> hostname cũ (nếu còn trống), status pending
sau 30 ngày: sweep xoá mềm zone và rule, DDoS policy, IP list của nó
```

## 6. Kiểm thử

- **Management:** gỡ từ từng trạng thái; hostname được giải phóng (zone mới cùng hostname tạo được); domain về `unverified` chỉ khi
  là zone cuối; change request đang chờ bị huỷ; zone đã gỡ không sửa được và rule của nó không ghi được; khôi phục trong và sau 30
  ngày, khi hostname đã bị dùng; hạn mức không đếm zone đã gỡ; sweep dọn đúng zone quá hạn; integration trên Postgres.
- **Control:** zone `removed` không xuất bản và rule-set dưới hostname cũ bị gỡ.
- **Portal:** typecheck, lint; chủ dự án kiểm trên trình duyệt.

## 7. Kế hoạch PR

1. **Management:** trạng thái, trường, migration, `remove`, `restore`, giải phóng hostname và domain, huỷ change request, chặn ghi lên
   zone đã gỡ, hạn mức, sweep 30 ngày.
2. **Portal:** nút "Gỡ zone" kèm cảnh báo DNS, danh sách zone đã gỡ với "Khôi phục" và số ngày còn lại.

## 8. Tiến độ

**PR 1 (management) xong.**

- `model`: trạng thái `removed`, transition `remove`/`restore`, trường `removedAt`/`removedHostname`, mã lỗi `zone_removed`,
  `hostname_taken`, `restore_expired`. Migration `0012_zone_removal` (hai cột và index trên `removedAt`).
- `zones/zone/remove.go`: action `remove` (`Requires: delete`) và `restore` (`Requires: update`), route trong `zone.Mount`.
  `remove` chạy trong một `Step`: chuyển trạng thái, đổi hostname, huỷ change request `draft`/`pendingReview` và trả domain về
  `unverified` với token mới khi là zone cuối của apex (hai việc sau làm dưới danh nghĩa hệ thống, `versions.AsAdmin`).
  `restore` kiểm hạn 30 ngày, hostname còn trống, rồi đi qua hạn mức gói như tạo zone mới.
- Chặn (D10) ở một chỗ, `guard.RefuseRemoved`: cập nhật và transition của zone (`Service.beforeChange`), mọi action ghi lên zone
  (`liveZone`: `verifyDns`, `testOrigin`, `syncConfigState`, khoá origin, Under Attack), mọi ghi rule/DDoS policy/IP list và
  rollback (`guard.ChangeControl` từ chối zone đã gỡ), đề xuất change request (`changes.Propose`). Gọi transition `remove`/`restore`
  trực tiếp trả 400. Hành động chỉ đọc (`validatePolicy`) vẫn chạy.
- Hạn mức (D8): `guard.Quota` trừ số zone `removed` của account.
- Sweep (D7): tác vụ "purge removed zones" trong `sweep` của `management-service` (`Service.PurgeRemoved`), mỗi lượt xoá mềm tối đa
  50 zone quá hạn cũ nhất cùng rule, DDoS policy, IP list của chúng trong một transaction, ghi audit `zone.purged`.
- Control: `sync.Zone` gỡ rule-set dưới `removedHostname` khi zone không được xuất bản (`management` đọc thêm trường này); resync vẫn
  dọn rule-set mồ côi nếu sự kiện bị lỡ.
- Test: unit (gỡ, khôi phục, từ chối, hạn mức, sweep, lỗi ở từng bước) và integration Postgres
  (`TestRemovingAndRestoringAZone`).

**PR 2 (portal) xong** (chủ dự án kiểm trên trình duyệt):

- `components/ZoneRemoval.tsx`: nút "Gỡ zone" trên trang zone, hỏi xác nhận và cảnh báo khi DNS còn trỏ về edge
  (`dnsRoutingStatus` là `routed`), xong quay về danh sách; zone đã gỡ hiện banner với số ngày còn khôi phục được và nút
  "Khôi phục" (hết hạn thì chỉ báo sắp bị xoá).
- Trang zone đã gỡ lấy tiêu đề từ `removedHostname`, không hiện nút chuyển trạng thái; `remove`/`restore` không bao giờ hiện như
  transition thường (cả trong hộp "Visualize workflow").
- Danh sách zone: zone đã gỡ hiện hostname thật kèm nhãn "Đã gỡ · còn N ngày"; lọc theo trạng thái `removed` để chỉ xem chúng.

## 9. Câu hỏi đã chốt (đều theo đề xuất)

- **Q1.** Giải phóng hostname bằng cách đổi sang `<zoneId>.removed.invalid` và giữ bản gốc ở `removedHostname` (D2)? **Đề xuất: có.**
  Cách khác: đổi index unique của metap để bỏ qua zone đã gỡ (phải sửa metap).
- **Q2.** Gỡ zone cuối cùng của một apex thì đặt lại xác minh domain (D3)? **Đề xuất: có.**
- **Q3.** Edge trả "unknown host" cho zone đã gỡ, portal cảnh báo trước khi gỡ (D5)? **Đề xuất: có.** Cách khác: chuyển tiếp không
  bảo vệ một thời gian.
- **Q4.** Khôi phục đưa zone về `pending` (D6)? **Đề xuất: có.** Cách khác: về trạng thái trước khi gỡ (nhưng domain có thể đã bị
  đặt lại).
- **Q5.** Sau 30 ngày xoá mềm zone và cấu hình của nó, giữ scan, incident, phiên bản cấu hình, audit (D7)? **Đề xuất: có.**

Ghi nhận thêm (không thuộc UC-33): domain dùng chung giữa account (mục 2) nghĩa là account B tạo zone dưới apex account A đã xác minh
sẽ được coi là đã xác minh. D3 chỉ đóng một phần (sau khi A gỡ hết); trường hợp A vẫn còn zone cần một quyết định riêng.
