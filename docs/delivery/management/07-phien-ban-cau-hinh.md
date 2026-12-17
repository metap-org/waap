# Phiên bản cấu hình và rollback: thiết kế để duyệt (2026-12-16)

Trạng thái: **đã duyệt (2026-12-16): chủ dự án nhận cả sáu đề xuất ở mục 8.** Đang làm theo kế hoạch ở mục 7; tiến độ ở mục 10. Cách đọc giống [06-may-quet-thiet-ke](06-may-quet-thiet-ke.md):
mục 3 là các quyết định đề xuất, mục 8 là các câu cần chủ dự án trả lời, mỗi câu có đề xuất ở đầu.

## 1. Bối cảnh

Chủ dự án chốt ngày 2026-12-09 ([00-plan](00-plan.md#phiên-bản-cấu-hình-và-rollback-chưa-xong-2026-12-09)):

- **Phiên bản cấu hình** là bản chụp mà `config-distributor` đóng gói mỗi lần đẩy cấu hình xuống edge. Nó gồm mọi thứ áp cho zone
  (whitelist/blacklist, WAF rule, DDoS, ...). Nó không phải một bản ghi cho mỗi lần sửa rule.
- **Rollback chắc chắn phải có**; cách làm tính sau.

Bản này trả lời "cách làm", cùng hai việc đi kèm:

- UC-47: theo dõi phát hành, tức edge báo ngược nó đang chạy bản nào.
- UC-48 và UC-49: xem, so sánh và rollback phiên bản.

## 2. Hiện trạng (đọc từ mã)

### `waf.policy_versions` (`m-management/zones/versions`)

- Mỗi thay đổi record qua rule service ghi một baseline trước và một version sau.
- Nội dung là DDoS policy, firewall rule và IP list **của zone**, kèm content hash để bỏ qua thay đổi không đổi nội dung.
- Action `rollback` ghi lại từng record (tạo, sửa, xoá). Thao tác này không nguyên tử: lỗi giữa chừng thì phải chạy lại.
- Change request ghi version khi được duyệt (`approved.go`); `WasApproved` dùng lịch sử này cho BR-40.

### Lệch với quyết định 2026-12-09

- Version sinh theo từng lần sửa, nên trùng vai trò với audit.
- Version thiếu những thứ vẫn áp cho zone:
  - rule và IP list toàn cục,
  - cài đặt zone (origin, chế độ enforce/monitor),
  - Under Attack.
- Version không biết edge đang chạy gì.

### `config-distributor`

- Mỗi lần biên dịch một zone, nó tính `configVersion = ruleset.ContentVersion(zone)`: hash của toàn bộ rule-set đã biên dịch, trừ thời
  điểm biên dịch.
- Edge chỉ nạp lại zone khi số này đổi. Cùng nội dung thì cùng số, nên resync định kỳ không tạo gì mới.
- Đây là nơi duy nhất biết "edge nhận gì". `Zone.configVersion` ở management không được dùng.

### Edge

- Không có định danh node. Không báo ngược gì ngoài security event.

## 3. Quyết định đề xuất

| # | Chủ đề | Đề xuất | Lý do |
|---|---|---|---|
| D1 | Phiên bản là gì | Mỗi lần `config-distributor` phát hành cho một zone một `contentVersion` **khác** bản gần nhất của zone đó, management ghi một `waf.config_versions`. Một phiên bản gồm: zone, account, số thứ tự trong zone, `contentVersion`, thời điểm phát hành, **bản chụp nguồn** (D2), **bản đã biên dịch** (JSON đưa xuống Redis), lý do (D4) | Đúng định nghĩa 2026-12-09: một phiên bản là một lần đẩy xuống edge, không phải một lần sửa. Nhiều thay đổi rơi vào cùng một lần biên dịch thì thành một phiên bản |
| D2 | Bản chụp nguồn | Gồm các record mà control đã đọc để biên dịch zone, mỗi record kèm `id` và `version`: trường cấu hình của zone (origin, chế độ, `underAttackUntil`), DDoS policy, firewall rule, IP list của zone, cùng rule và IP list toàn cục | Bản biên dịch không đổi ngược thành record được. Rollback cần record nguồn |
| D3 | Ai ghi phiên bản | `config-distributor` ghi qua REST sau khi `Publish` thành công, bằng user của nó. Vai trò `control_plane` có thêm quyền `create` trên `waf.config_versions`. Management đánh số và từ chối bản trùng `contentVersion` với bản gần nhất của zone (khoá theo zone) | Chỉ control biết bản nào thực sự xuống Redis. Management không phải biên dịch lại |
| D4 | Lý do và người thay đổi | Phiên bản không lưu "ai sửa". Màn hình suy ra từ audit trail của zone trong khoảng thời gian giữa phiên bản trước và phiên bản này (người sửa, change request đã duyệt). Không có mục audit nào thì hiện "tự động" (entry hết hạn, rule toàn cục đổi, resync). Rollback ghi lý do `rollback` cùng số phiên bản được khôi phục | Audit đã là nguồn sự thật về "ai". Lưu lại lần nữa thì hai nguồn sẽ lệch nhau |
| D5 | Rollback | Action `rollback` trên một `waf.config_versions`. Management so bản chụp nguồn với hiện tại và lập danh sách thao tác (tạo, sửa, xoá) cho các record **của zone** cùng cài đặt zone, rồi đi qua kiểm soát thay đổi: account `off` thì áp trong một `Step` (nguyên tử); `review`/`fourEyes` thì tạo change request chứa đúng danh sách đó. Bản biên dịch mới xuất hiện qua đường thường (outbox, control) thành phiên bản lý do `rollback` | Một đường ghi duy nhất, nên portal và edge không lệch nhau. Tôn trọng 4-eyes. Nguyên tử, khác rollback hiện tại |
| D6 | Những gì rollback không khôi phục | Không khôi phục ba thứ sau, và màn hình nói rõ từng thứ trước khi xác nhận: rule/IP list **toàn cục** (chúng áp cho mọi zone); Under Attack (kênh khẩn cấp, theo [04-under-attack](04-under-attack.md)); rule tạm đã hết hạn (khôi phục thì nó cũng không áp nữa) | Rollback một zone không được đổi zone khác. Kênh khẩn cấp không đi qua change request |
| D7 | Giữ bao nhiêu | 100 phiên bản gần nhất mỗi zone. Bản đang chạy và bản đích của một change request đang mở không bao giờ bị xoá. Lượt định kỳ (`m-management/sweep`) dọn phần thừa | Bản chụp nguồn và bản biên dịch có thể lớn (zone nhiều rule). Một trăm bản đủ cho nhiều tuần thay đổi bình thường |
| D8 | Edge báo ngược (UC-47) | Mỗi node edge có `NODE_ID` (mặc định là hostname). Cứ 30 giây, node gửi control `POST /ingest/status` với `{nodeId, zones: {zoneId: configVersion}}`, kèm `INGEST_TOKEN`. Control giữ trạng thái này trong Redis với TTL 2 phút cho mỗi node. Khi một phiên bản mới có mặt trên mọi node còn sống, control ghi `rolledOutAt` cùng số node vào phiên bản đó ở management, mỗi phiên bản một lần ghi | Edge vẫn không gọi management. Management nhận một lần ghi cho mỗi phiên bản, không phải mỗi lần node báo |
| D9 | Số phận `waf.policy_versions` | Ngừng ghi mới khi `waf.config_versions` chạy. Giữ bảng chỉ đọc 90 ngày để xem lịch sử cũ, rồi xoá bằng migration. `WasApproved` (BR-40) chuyển sang đọc change request đã duyệt của zone | Hai loại phiên bản song song sẽ gây nhầm |
| D10 | Quyền | Đọc `waf.config_versions`: scope account, như zone. Rollback: quyền sửa rule của zone (`RuleEditors`) cộng kiểm soát thay đổi của account. Ghi: chỉ `control_plane` | Như các thao tác policy hiện có |

## 4. Luồng

```
portal: sửa rule / duyệt change request / rollback
  -> management ghi record (outbox, cùng transaction)
  -> config-distributor biên dịch zone, contentVersion mới?
       có  -> Publish vào Redis -> POST waf.config_versions (bản chụp nguồn + bản biên dịch)
       không -> không làm gì (resync định kỳ đi nhánh này)
edge: nạp bản mới; cứ 30 giây báo control {nodeId, zone -> configVersion}
control: phiên bản có mặt trên mọi node còn sống -> ghi rolledOutAt vào phiên bản đó
portal: tab Phiên bản của zone
  - danh sách: số, thời điểm, lý do, ai sửa (từ audit), trạng thái lan truyền
  - so sánh hai phiên bản: trên bản chụp nguồn
  - rollback: hiện danh sách thao tác cùng những gì không khôi phục (D6),
    rồi áp ngay hoặc tạo change request
```

## 5. Hợp đồng mới

- **`waf.config_versions`** (management): `zoneId`, `accountId`, `number`, `contentVersion`, `publishedAt`, `reason`
  (`change`|`automatic`|`rollback`), `restoredFrom`, `sources` (JSON), `compiled` (JSON), `rolledOutAt`, `nodes`.
  - Unique theo `(zoneId, number)`.
  - Scope account.
  - Không ai sửa tay được; chỉ control ghi.
- **`POST /ingest/status`** (control): nhận báo cáo của edge, xác thực bằng ingest token, giới hạn số zone mỗi lần báo.
- **Redis**:
  - `waf:edge:status:<nodeId>`: mỗi node một khoá, TTL 2 phút.
  - Không đổi gì trong hợp đồng rule-set (`contracts/ruleset`).

## 6. Kiểm thử

- **Control:** cùng nội dung không tạo phiên bản. Nội dung đổi thì tạo đúng một phiên bản. Bản chụp nguồn khớp đúng những gì đã biên dịch.
- **Management:**
  - Rollback lập đúng danh sách thao tác. Rollback bỏ qua record toàn cục, Under Attack và rule đã hết hạn.
  - Account `off`: rollback áp nguyên tử (lỗi giữa chừng thì không còn gì).
  - Account `review`/`fourEyes`: rollback ra change request.
  - Đánh số an toàn khi hai bản đến cùng lúc.
- **Edge và control:** báo trạng thái; node im lặng quá TTL không còn được tính; `rolledOutAt` chỉ ghi một lần.
- **Tích hợp:** đi trọn vòng sửa rule, phiên bản, rollback, phiên bản `rollback`, trên Postgres thật. Control dùng bản giả.

## 7. Kế hoạch PR

1. **Phiên bản được ghi:**
   - Entity `waf.config_versions` và migration.
   - Control ghi phiên bản sau `Publish`.
   - Vai trò `control_plane` có thêm quyền `create`.
   - Lượt dọn (D7).
2. **Màn hình:** tab Phiên bản mới (danh sách, so sánh, ai sửa từ audit), thay tab cũ.
3. **Rollback:** action mới đi qua kiểm soát thay đổi (D5, D6); `WasApproved` đọc change request (D9); ngừng ghi `waf.policy_versions`.
4. **Edge báo ngược:** `NODE_ID`, `/ingest/status`, Redis, `rolledOutAt`; portal hiện trạng thái lan truyền (UC-47).
5. **Dọn:** tài liệu; sau 90 ngày, migration xoá `waf.policy_versions`.

PR 1 đến 3 làm theo thứ tự. PR 4 làm độc lập, nhưng phải triển khai edge trước control.

## 8. Câu cần chủ dự án quyết (đề xuất ở đầu mỗi dòng)

- **Q1.** Phiên bản là mỗi lần `contentVersion` đổi khi phát hành xuống edge (D1), không phải mỗi lần sửa? **Đề xuất: có**, đúng chốt 2026-12-09.
- **Q2.** Rollback đi qua change request khi account bật kiểm soát thay đổi (D5)? **Đề xuất: có.** Cách khác là coi rollback là kênh khẩn cấp
  như Under Attack. Như vậy nhanh hơn, nhưng là một đường vượt 4-eyes.
- **Q3.** Rollback không khôi phục rule toàn cục, Under Attack và rule đã hết hạn (D6)? **Đề xuất: có**, kèm cảnh báo rõ trên màn hình.
- **Q4.** Giữ 100 phiên bản mỗi zone (D7)? **Đề xuất: 100**, đổi được bằng biến môi trường. Cách khác là giữ theo thời gian (90 ngày).
- **Q5.** Edge báo trạng thái 30 giây một lần, node im lặng 2 phút thì coi là đã rời (D8)? **Đề xuất: có.**
- **Q6.** Bỏ `waf.policy_versions`: ngừng ghi ở PR 3, giữ chỉ đọc 90 ngày rồi xoá (D9)? **Đề xuất: có.** Cách khác là chuyển dữ liệu cũ sang
  bảng mới. Cách này không đáng làm, vì bản cũ thiếu phần toàn cục và cài đặt zone.

## 9. Rủi ro

- **Kích thước.** Bản chụp nguồn và bản biên dịch của zone nhiều rule có thể tới vài trăm KB mỗi phiên bản. D7 giới hạn số bản. Nếu vẫn lớn,
  chỉ lưu bản chụp nguồn và biên dịch lại khi cần so sánh bản đã biên dịch.
- **Biên dịch dồn dập.** Sửa nhiều rule liên tiếp sinh nhiều phiên bản gần nhau. Chấp nhận được: mỗi phiên bản đúng là một lần edge đổi
  cấu hình. Nếu thấy nhiễu, thêm khoảng chờ gộp ở control (ví dụ 2 giây) mà không đổi thiết kế.
- **Control ghi phiên bản thất bại** (management không trả lời). Rule-set đã xuống Redis nhưng thiếu phiên bản. Lần resync kế (tối đa 1
  phút) thấy `contentVersion` hiện tại chưa có phiên bản nào thì ghi bù. Vì vậy control so với phiên bản đã ghi gần nhất, không so với bộ nhớ
  của nó.
- **Rollback giữa lúc có thay đổi khác.** Rollback lập danh sách thao tác theo `version` của từng record. Record đã đổi thì lỗi version
  conflict, và người dùng phải lập lại rollback.

## 10. Tiến độ

- **PR 1, xong:**
  - **Entity và migration:** `waf.config_versions` (migration `0005`).
  - **Đánh số** (`m-management/zones/configversion`):
    - khoá theo zone, unique `(zoneId, number)`;
    - nội dung trùng bản mới nhất thì không ghi gì;
    - lấy account của zone, giữ `CONFIG_VERSIONS_KEPT` bản (mặc định 100);
    - sau khi ghi, client chỉ sửa được `rolledOutAt` và `nodes`.
  - **Control** (`sync.Recorder`):
    - ghi phiên bản sau mỗi lần `Publish`, kèm bản chụp nguồn (mọi trường của từng record, cùng lock version) và bản biên dịch;
    - nhớ `contentVersion` đã ghi của từng zone, nên resync không gọi management;
    - ghi thất bại thì thử lại ở lần phát hành kế của zone.
  - **Quyền:** vai trò `control_plane` có thêm quyền ghi `waf.config_versions`.
- **PR 2, xong:** tab Phiên bản của zone có phần "Phiên bản cấu hình" (`m-web/src/pages/zone/ZoneConfigVersions.tsx`):
  - **Danh sách:** số, thời điểm phát hành, người thay đổi, trạng thái lan truyền.
  - **Người thay đổi:** suy từ audit trail của zone (kể cả record con) trong khoảng giữa phiên bản trước và phiên bản này. Không có ai thì
    hiện "không do người sửa".
  - **So sánh:** xem thay đổi so với bản trước, hoặc so hai phiên bản bất kỳ, trên bản chụp nguồn.
  - **Lịch sử cũ:** `policy_versions` vẫn hiện bên dưới, kèm rollback, cho tới PR 3.
- **PR 3, xong:** rollback trên phiên bản cấu hình (`m-management/zones/rollback`):
  - **Lập kế hoạch** (`PlanRollback`): so bản chụp nguồn của phiên bản với hiện tại, ra danh sách thao tác cho record của zone và
    cài đặt traffic của zone. Xoá đứng trước. Record bị một lần rollback trước tạo lại có id mới, nên record **cùng giá trị** thay
    cho record cũ: rollback hai lần về cùng một phiên bản thì lần sau không làm gì.
  - **Không khôi phục** (D6): rule và IP list toàn cục, Under Attack, rule tạm đã hết hạn. Kết quả liệt kê chúng (`skipped`), và
    change request ghi lại trong phần mô tả.
  - **Kiểm soát thay đổi** (D5): account `off` thì áp ngay, nguyên tử, qua `changes.Service.ApplyNow` (cùng kiểm tra, quyền, diff
    và audit `change.applied` như khi duyệt); `review`/`fourEyes` thì tạo change request nháp "Rollback to config version N" để gửi
    duyệt ở tab Thay đổi.
  - **`restoredFrom`:** management tự điền khi nội dung mới phát hành trùng `contentVersion` của một phiên bản cũ hơn. Client không
    ghi được trường này.
  - **Ngừng ghi `waf.policy_versions`** (D9): không còn ghi khi sửa rule, áp preset hay duyệt change request. Bảng còn đọc được.
    Action `rollback` cũ đã bỏ, cùng mã lỗi `rollback_not_approved` và `WasApproved`. BR-40 giờ được đảm bảo vì rollback đi qua
    kiểm soát thay đổi.
  - **Kiểm "không gia hạn" của kênh khẩn** (BR-6) đọc lịch sử 72 giờ từ bản chụp nguồn của phiên bản cấu hình. Hệ quả: rule tạm
    bị gỡ rồi thêm lại **trước khi** control kịp phát hành (thường vài giây) thì không bị phát hiện.
  - **Portal:** nút "Khôi phục" trên từng phiên bản cũ, hộp xác nhận nói rõ những gì không khôi phục, thông báo theo kết quả (đã
    khôi phục, zone đã đúng như vậy, hoặc đã tạo change request). Phần lịch sử cũ chỉ còn để xem.
- **PR 4, xong:** edge báo ngược (UC-47, D8):
  - **Edge** (`e-edge/status`): cứ `STATUS_INTERVAL_SECONDS` (30) gửi `POST /ingest/status` với `{nodeId, zones: {zoneId:
    configVersion}}` và `INGEST_TOKEN`. `NODE_ID` mặc định là hostname. Báo cả khi không có zone nào, để node vẫn được tính là còn
    sống. Gửi lỗi thì chỉ ghi log.
  - **Control:** `/ingest/status` kiểm tra rồi giữ báo cáo ở `waf:edge:status:<nodeId>`, TTL 2 phút (tối đa 50.000 zone mỗi lần).
    `rollout.Tracker` cứ `ROLLOUT_INTERVAL_SECONDS` (30) đọc các node còn sống. Phiên bản nào mọi node đều chạy cho zone của nó
    thì ghi vào management qua `MarkRolledOut`: tìm phiên bản mới nhất của zone có đúng `contentVersion` đó, rồi ghi `rolledOutAt`
    và số node nếu chưa có. Node chưa có zone thì chưa tính là đã nhận.
  - **Một lần ghi mỗi phiên bản:** control nhớ phiên bản đã đánh dấu của từng zone; management bỏ qua phiên bản đã có
    `rolledOutAt`. Phiên bản chưa được ghi ở management (edge nhận trước khi control kịp ghi) thì lần kiểm sau thử lại.
  - **Giới hạn:** phiên bản bị thay trước khi tới đủ mọi node thì không bao giờ có `rolledOutAt`. Không có node nào báo thì không
    phiên bản nào được đánh dấu.
  - **Cảnh báo (2026-12-17):** alert policy có trường `kind`; loại `rolloutStalled` báo khi phiên bản mới nhất của một zone chưa có
    `rolledOutAt` sau `windowMinutes` phút (mặc định 10) kể từ `publishedAt`. Mỗi phiên bản báo một lần, qua cùng kênh và nhật ký
    notification. Đọc tối đa 500 phiên bản mới nhất; không phiên bản nào trong số đó có `rolledOutAt` thì coi như edge không báo
    trạng thái và không cảnh báo gì (migration `0006`).
  - **Portal:** cột Edge của tab Phiên bản đã đọc `rolledOutAt` và `nodes` từ PR 2, không cần đổi.
- PR 5: chưa làm.

