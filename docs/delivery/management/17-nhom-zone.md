# Nhóm zone để phân quyền (UC-34, UC-07)

**Trạng thái: đã xong PR 0–4 (2026-12-27); PR 5 chờ metap phát hành.** Chủ dự án nhận mọi đề xuất ở mục 9; quyết định ở
[ADR-0059](../../architecture/09-adr/0059-zone-groups.md). Tiến độ từng PR ở mục 10.

Đặc tả: F1.2.2 và FR-1-05 (gán vai trò ở bốn cấp org, account, nhóm zone, zone; quyền là hợp của mọi lần gán; người có vai trò ở một
zone không thấy zone khác), F2.5.1 và FR-2-15 (nhóm zone dùng để phân quyền và lọc). Org không còn trong waap (một database, không
tenant), nên bốn cấp còn là: toàn hệ thống, account, nhóm zone, zone.

## 1. Vấn đề

Hôm nay vai trò gán được ở hai cấp: toàn hệ thống hoặc một account. Một account có 50 website do ba đội phụ trách thì mỗi người hoặc
thấy cả 50, hoặc không thấy gì. Cách lách là tách thành nhiều account, nhưng khi đó gói, kiểm soát thay đổi, domain và SSO cũng bị tách
theo.

Ví dụ cần làm được: An là `security_analyst` của nhóm "Bán hàng" (12 zone) và `viewer` của riêng zone `blog.acme.com`. An sửa rule của 12
zone kia, chỉ xem zone blog, và không biết các zone còn lại tồn tại.

## 2. Đề xuất

- **Nhóm zone** là một bản ghi của account: tên, mô tả. Một zone thuộc **nhiều nhất một nhóm**, cùng account với nó.
- Vai trò gán được trên **nhóm** hoặc trên **một zone**, như đang gán trên account.
- Vai trò trên nhóm có nghĩa là vai trò đó trên từng zone **đang** ở trong nhóm. Thêm hay bớt zone thì quyền đổi theo ngay ở request kế
  tiếp.
- Người chỉ có quyền ở nhóm không thấy rule chung, domain và cài đặt của account.

## 3. Quyết định đề xuất

| # | Chủ đề | Chọn | Lý do |
|---|---|---|---|
| D1 | Số nhóm mỗi zone | Một hoặc không | Dễ trả lời "ai vào được zone này"; kế thừa policy sau này (F5.1.7) cần đúng một cấp cha. Trường hợp chồng nhau thì gán thêm vai trò trên từng zone |
| D2 | Cách tính quyền | Vai trò trên nhóm được mở ra thành vai trò trên từng zone của nhóm, lúc nhận diện người gọi (mục 4) | Đổi thành viên nhóm chỉ sửa một trường của zone, không phải ghi lại rule, finding, incident |
| D3 | Cấp zone | Làm luôn | Theo D2 thì cấp zone đã có sẵn, và FR-1-05 yêu cầu |
| D4 | Vai trò `admin` trên nhóm, zone | Không có tác dụng | `admin` kéo theo xoá zone, chuyển zone sang account khác và cấu hình SSO: đó là việc của account. Muốn trao quyền rộng ở nhóm thì tạo vai trò riêng |
| D5 | Ai tạo nhóm, đưa zone vào nhóm | Admin account và operator | Đưa zone vào nhóm là cấp quyền cho cả nhóm người. Người có quyền sửa zone không vì thế mà đổi được nhóm |
| D6 | Ai gán người vào account, nhóm, zone | Admin của account và operator (từ PR 5; trước đó chỉ operator) | Khách hàng tự quản lý người của mình (câu 2, mục 9) |
| D7 | Tạo zone trong nhóm | Người có quyền tạo zone ở nhóm tạo được, và phải chọn nhóm; zone vào account của nhóm | Không có zone nào do họ tạo mà chính họ không thấy |
| D8 | Xoá nhóm | Từ chối khi còn zone (`409 zone_group_not_empty`). Khi xoá được thì gỡ mọi vai trò trên nhóm trong cùng transaction | Không ai mất quyền vì một cú bấm nhầm |
| D9 | Giới hạn | 100 nhóm mỗi account, 200 zone mỗi nhóm | Chặn danh sách zone trong câu truy vấn và token đọc event phình ra |

## 4. Cách tính quyền

metap đọc các vai trò theo phạm vi của người gọi ở mỗi request. Đề xuất thêm vào metap **một điểm nối** để sản phẩm thay danh sách đó
trước khi kiểm quyền. waap dùng nó như sau:

```
vai trò đã gán:   security_analyst @ zone_group:ban-hang      viewer @ zone:blog
đọc một lần:      các zone có zoneGroupId = ban-hang  →  z1 … z12
vai trò hiệu lực: security_analyst @ zone_group:ban-hang, zone:z1 … zone:z12      viewer @ zone:blog
```

Mỗi vai trò trên một zone còn kèm vai trò trên `zone_history:<account>/<zone>`: phần lịch sử của zone trong account hiện tại (mục 5).

Sau bước này engine của metap làm phần còn lại, không phải sửa: mỗi entity khai thêm scope `zone`, và danh sách, đọc, ghi, action, kiểm
quyền tạo đều theo đó. Các điểm cần giữ:

- Người không giữ vai trò nào trên nhóm thì không tốn thêm truy vấn. Người có thì tốn một truy vấn có index mỗi request, không cache, nên
  chuyển zone ra khỏi nhóm có tác dụng ngay. Bản thân vai trò vẫn theo cache sẵn có của metap.
- Truy vấn lỗi thì trả 503. Không trả 401 (portal sẽ tưởng hết phiên), và không chạy tiếp với quyền thiếu.
- `admin` trên `zone_group` và `zone` bị bỏ ở bước này (D4), nên cũng không qua được mức `scopeAdmin` của SSO.
- `/auth/me` và nhật ký vẫn hiện vai trò **đã gán**, không hiện danh sách đã mở ra.
- API key và service account đi cùng đường, nên không có lối vòng.

## 5. Dữ liệu và phạm vi

Entity mới `waf.zone_groups` (`waf_zone_groups`): `accountId` (không đổi sau khi tạo), `name` (duy nhất trong account), `description`.
Scope: `account` và chính nó (`zone_group`), nên người của nhóm đọc được tên nhóm. Zone thêm `zoneGroupId`, có index.

| Entity | Scope thêm | Ghi chú |
|---|---|---|
| `waf.zones` | `zone_group` (`zoneGroupId`), `zone` (chính nó) | `zone_group` cần cho lúc tạo zone, khi id của zone chưa có |
| `waf.firewall_rules`, `waf.ddos_policies`, `waf.ip_access_lists` | `zone` (`zoneId`) | Bản ghi áp cho mọi zone không có `zoneId`: người của nhóm không đọc, không sửa được |
| `waf.change_requests`, `waf.config_versions`, `waf.policy_versions` | `zone_history` (`zoneKey`) | Xem dưới bảng |
| `waf.scan_jobs`, `waf.incidents` | `zone_history` (`zoneKey`) | |
| `waf.scan_findings` | `zone_history` (`zoneKey`) | Trước chỉ có `scanJobId`: thêm `zoneId`, chép từ scan job, migration điền cho dữ liệu cũ |
| `waf.domains`, `waf.accounts`, gói, hoá đơn | không thêm | Thuộc account |
| `waf.false_positives` | không thêm | Hôm nay cũng chưa theo account; làm chung một đợt riêng |

**Vì sao lịch sử có scope riêng.** Khi zone chuyển account, rule đi theo zone, còn scan, finding, incident, phiên bản cấu hình và change
request ở lại account cũ (ADR-0058). Nếu các bản ghi này chỉ theo `zoneId` thì người mà account mới cho vào zone sẽ đọc được lịch sử của
account cũ. Vì vậy chúng mang `zoneKey` = `<accountId>/<zoneId>`, metap tự tính ở mỗi lần ghi (`m-management/zonehistory`), và quyền trên
zone chỉ mở đúng cặp account hiện tại với zone đó.

## 6. Hành vi

**Đổi nhóm của zone.** Action `setZoneGroup` trên zone, `{zoneGroupId}` hoặc null để ra khỏi nhóm. Cần quyền sửa `waf.zone_groups` trong
account của zone; nhóm phải cùng account. Ghi thẳng `zoneGroupId` bằng PATCH bị từ chối (thêm vào `protectedFields` của
`zones/guard/ownership.go`). Không qua kiểm soát thay đổi, vì không đổi cách edge xử lý traffic; có nhật ký.

**Tạo zone.** Người của nhóm không đọc được account, nên hệ thống lấy account từ nhóm và tự kiểm account còn mở, hạn mức gói và số zone của
nhóm.

**Duyệt thay đổi.** Người có quyền sửa rule trên nhóm duyệt được change request của zone trong nhóm (không phải của chính mình khi
`fourEyes`). Số người duyệt tối thiểu của account **không** tính họ: cài đặt này áp cho mọi zone, mà họ chỉ duyệt được một phần. Vì vậy
cảnh báo thiếu người duyệt có thể vẫn hiện dù từng nhóm đã đủ người.

**Chuyển zone, gỡ zone.** Chuyển sang account khác thì zone ra khỏi nhóm và mọi vai trò gán riêng trên zone bị gỡ, cùng transaction. Zone đã
gỡ giữ nhóm để khôi phục; nó không cản việc xoá nhóm, khi đó zone khôi phục về trạng thái không nhóm. Xoá hẳn sau 30 ngày thì gỡ luôn vai
trò trên zone.

**Security event.** Quyền đọc event chỉ giới hạn được theo zone. Vai trò trong account được đổi thành vai trò trên từng zone của account
trước khi ký token đọc (`zoneaccount.ByZone`, PR 0; trước đó họ bị 403); vai trò trên nhóm đã thành vai trò trên zone từ bước ở mục 4.
`a-api` không phải đổi. Che dữ liệu request (`waf.request_data`) cũng tính thêm vai trò trên
zone.

**Rule chung.** Rule áp cho mọi zone vẫn chạy trên zone của nhóm, nhưng người của nhóm không thấy. Action `commonRules` của zone trả về số rule
và số danh sách IP chung đang có hiệu lực, để trang zone nói "Có N rule chung của hệ thống cũng áp cho zone này". Phiên bản cấu hình chứa cả rule
chung (`sources`, `compiled`): người chỉ đọc được phiên bản qua vai trò trên nhóm hoặc zone thì nhận bản đã bỏ các rule đó, và không tìm kiếm
được theo hai trường này (`zones/configversion/common.go`). Người có vai trò trong account hoặc toàn hệ thống vẫn thấy như trước.

**Gán người.** Admin account thêm người vào account, nhóm và zone của mình bằng email; người chưa có tài khoản thì nhận thư mời. metap hỏi
`zonegroup.Roles.Parent` để biết nhóm hay zone thuộc account nào. Họ không thấy danh sách người của cả hệ thống, không nhận link mời (chỉ
operator nhận khi email không gửi được), không tự gỡ vai trò `admin` của mình, và không thêm được người có tên miền mà SSO của account khác
đã xác minh. Quy tắc và lý do: roadmap 134 của metap-docs. Người mới chỉ vào được khi đã cấu hình SMTP.

**Hạn mức thư mời.** Trong 24 giờ, mỗi admin account gửi tối đa 50 lời mời và mỗi địa chỉ nhận tối đa 5; vượt thì 429 `invite_limit`. Operator
không bị giới hạn. Đổi bằng `INVITES_PER_ADMIN` và `INVITES_PER_ADDRESS` (metap 1.8.0).

**Ai thấy email của ai.** `GET /tenant-users` chỉ trả cho một người chính họ và những người có vai trò trong cùng account: trên account, trên
nhóm hoặc trên zone của account đó (`zonegroup.Roles.InAccountsOf`, nối qua `app.Options.PeopleScopes`). Người chỉ có vai trò trên một zone cũng
thấy người của cả account. Ai giữ vai trò trên toàn hệ thống (operator, SOC) thấy tất cả. Portal ghi "Người khác" kèm đầu id khi server không trả
email, ví dụ với việc do operator làm.

**SSO.** Kết nối SSO không gắn với nhóm. Lần đầu đăng nhập qua SSO của account, người đã có vai trò ở nhóm hoặc zone bị từ chối, vì metap coi
đó là quyền ngoài account (D3 của [16](16-sso-theo-account.md)). Cách đi: đăng nhập SSO một lần rồi mới gán vào nhóm.

## 7. Portal

- **Account › Nhóm zone** (`/accounts/:id/zone-groups`): danh sách nhóm, số zone, tạo, sửa, xoá. Hộp **Thành viên** dùng chung cho account,
  nhóm và zone (`ScopeMembersDialog`), hiện với operator và admin của account; ở nhóm và zone không chọn được vai trò `admin`.
- Admin của một account cũng thấy mục Account ở menu, để vào được nhóm zone và SSO của mình.
- **Danh sách zone:** tên nhóm là nhãn cạnh hostname, bộ lọc nhóm ở đầu trang (FR-2-15).
- **Thêm zone:** chọn nhóm của account đang chọn; người chỉ làm việc trong nhóm thì bắt buộc chọn.
- **Trang zone:** thẻ Nhóm zone (đổi nhóm, người của riêng zone); tab Rule và Danh sách IP nói có bao nhiêu mục chung cũng áp cho zone.

## 8. Phương án đã cân nhắc

| Phương án | Vì sao không |
|---|---|
| Chép `zoneGroupId` sang mọi bản ghi con, như `accountId` | Mỗi lần đổi nhóm phải ghi lại mọi finding, incident, phiên bản cấu hình của zone, làm tăng version và gây xung đột với người đang sửa. `accountId` chịu được vì chuyển account rất hiếm |
| Phân quyền theo tag | Ai sửa được tag thì tự cấp được quyền; gõ sai tag là mất hoặc thừa quyền |
| Chỉ gán theo từng zone, không có nhóm | 12 zone nhân 5 người là 60 lần gán, thêm zone là gán lại |
| Tách account theo đội | Tách luôn gói, kiểm soát thay đổi, domain, SSO |

## 9. Chủ dự án đã quyết (nhận mọi đề xuất)

| # | Câu hỏi | Quyết định |
|---|---|---|
| 1 | Một zone thuộc một nhóm hay nhiều nhóm? | Một (D1) |
| 2 | Admin account có tự gán người vào account, nhóm và zone của mình không? | Có, nhưng là việc kế tiếp, không nằm trong đợt này: phải mở API gán vai trò của metap cho admin theo phạm vi và chặn họ cấp quyền cao hơn mình |
| 3 | `admin` trên nhóm có được xoá, chuyển zone không? | Không (D4) |
| 4 | Người của nhóm có thấy nội dung rule chung không? | Không, chỉ thấy số lượng |
| 5 | Sửa lỗi event 403 của vai trò theo account trước, tách riêng? | Có: là lỗi đang có, sửa được trong waap mà không chờ nhóm zone |

## 10. Chia PR

| PR | Nơi | Nội dung |
|---|---|---|
| 0 | waap | Đọc event với vai trò theo account (câu 5); portal gán được vai trò `admin` trong một account |
| 1 | metap #246 | `app.Options.ScopedRoles`: điểm nối thay danh sách vai trò theo phạm vi (cộng thêm, không migration); cần một bản phát hành trước PR 2 |
| 2 | waap (nhánh `claude/zone-groups`) | `waf.zone_groups`, `zoneGroupId`, scope `zone`, `setZoneGroup`, `zoneId` của finding, `zoneKey`, chuyển và gỡ zone, migration |
| 3 | waap (nhánh `claude/zone-groups-reads`) | Dữ liệu request theo zone; bỏ rule chung khỏi phiên bản cấu hình; action `commonRules` |
| 4 | waap (nhánh `claude/zone-groups-portal`) | Portal |
| 5 | metap #248, rồi waap (nhánh `claude/account-members`) | Admin account tự gán người |

Khi triển khai PR 2: chạy `migrate up` (migration `0021`, điền `zoneId` và `zoneKey` cho bản ghi cũ), rồi chạy lại `waf-bootstrap` để các
vai trò có quyền đọc `waf.*` đọc được `waf.zone_groups`.

Test bắt buộc ở PR 2 (`m-management/zones/integration/zone_groups_postgres_test.go`), với Postgres và vai trò thật: người của nhóm không đọc, liệt kê, đếm hay sửa được bất cứ bản ghi nào của zone ngoài
nhóm, với **từng** entity ở mục 5; zone ra khỏi nhóm thì mất quyền ở request kế tiếp; không tự đổi được `zoneGroupId`; `admin` trên nhóm
không mở được SSO, không xoá và không chuyển được zone.

## 11. Ngoài phạm vi

Thao tác hàng loạt trên nhóm (F2.5.2), kế thừa policy theo nhóm (F5.1.7), nhóm lồng nhau, alert policy theo nhóm, SSO cấp vai trò ở nhóm.
