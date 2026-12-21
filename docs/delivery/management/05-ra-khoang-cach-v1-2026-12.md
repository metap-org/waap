# Rà khoảng cách v1 theo 4 trụ cột (2026-12-15)

Đối chiếu 4 trụ cột v1 ([`CLAUDE.md`](../../../CLAUDE.md), [01-product-vision](../../management/01-product-vision.md)) với đặc tả portal
([07-portal-features](../../management/07-portal-features.md), [08-module-detail-specs](../../management/08-module-detail-specs.md)) và với mã ở
`master` (waap đã ghim metap v1.1.0). Bổ sung cho bảng theo use case ở [00-plan mục 7](00-plan.md#7-trạng-thái-thực-tế-2026-11-21): bảng đó đi theo lát cắt
S0–S6 và không có lát cắt nào cho quét lỗ hổng; bản này đi theo trụ cột.

Cách đọc: **Chạy được** = dùng được đầu–cuối (portal, API, edge khi cần); **Thiếu** = chưa có, kèm mức ưu tiên đặc tả ghi (P0/P1).
Chỉ đọc mã, chưa thử trên trình duyệt.

## Tóm tắt

| Trụ cột | Đánh giá | Thiếu lớn nhất |
|---|---|---|
| 1. DDoS L7 | Gần đủ | Edge chưa báo ngược đã áp cấu hình nào (UC-47) |
| 2. WAF / firewall rule | Gần đủ | Xem event theo rule (P1); phiên bản cấu hình và rollback cần làm lại (đã ghi 2026-12-09) |
| 3. Quét lỗ hổng | Chạy được (từ 2026-12-15) | Image máy quét đã dựng và chạy thử 2026-12-21; phạm vi theo từng zone (chờ scope zone) |
| 4. Analytics, alert, incident | Chạy được (đánh giá tự chạy; email từ 2026-12-20) | Nhật ký notification chưa lưu lý do gửi lỗi |

Lúc rà (2026-12-15), trụ cột 3 và 4 là chỗ sản phẩm hứa mà chưa giữ được: một khách bật alert sẽ không bao giờ nhận cảnh báo nếu không ai bấm "Đánh giá ngay", và một scan job
không bao giờ chạy.

## 1. DDoS L7

**Chạy được.** Form một-một trong tab DDoS của zone (bật/tắt, 4 mức sensitivity, ngưỡng, cửa sổ, hành động); `config-distributor` biên dịch xuống rule-set
(`compile.go`), edge áp và ghi `triggeredByName` (`e-edge/evaluate`). Under Attack có (bật/tắt, tự tắt, challenge proof-of-work), preset ở onboarding.

**Thiếu.**
- UC-47: edge không báo ngược đã áp bản cấu hình nào, nên portal không biết lúc nào thay đổi có hiệu lực.
- Bật Under Attack từ một incident (đã ghi ở 00-plan, UC-67).

## 2. WAF / firewall rule

**Chạy được.** Một engine cho WAF custom, rate limit, IP và geo (`FirewallRulesPanel`): builder điều kiện AND/OR kèm chế độ JSON nâng cao, thứ tự theo
`priority` (đổi chỗ hai rule), form rate limit riêng, quốc gia, danh sách IP với thêm nhiều IP một lần (`IpAccessListPanel`), rule tạm có hạn (`expiresAt`),
rule và danh sách toàn cục, change request và duyệt theo account (mặc định tắt).

**Thiếu.**
- **Xem event của một rule** (P1, workflow #2 của SOC): event có `triggeredBy` nhưng chưa có đường từ rule sang danh sách event đã khớp nó.
- **Phiên bản cấu hình và rollback** cần làm lại theo quyết định 2026-12-09 ([00-plan](00-plan.md#phiên-bản-cấu-hình-và-rollback-chưa-xong-2026-12-09)):
  version hiện tại là một bản ghi mỗi lần sửa, chưa phải bản edge đang chạy; JA4 chưa có. Còn câu hỏi thiết kế mở ở đó.
- Kéo-thả thứ tự (P1): hiện đổi chỗ từng cặp, dùng được nhưng kém tiện với danh sách dài.

## 3. Quét lỗ hổng

**Có.** Entity `waf.scan_jobs` (workflow queued/running/succeeded/failed) và `waf.scan_findings` (workflow remediation), action `run`, callback
`POST /internal/scan-jobs/{id}/findings` nhận kết quả, tab Scans của zone, trang Findings (lọc severity, trạng thái, chuyển trạng thái).

**Cập nhật 2026-12-15: ba mục dưới đây đã xong.** Máy quét là `c-scanner` (nuclei), lịch chạy trong lượt định kỳ của
`management-service`, tab Scans có bộ chọn lịch ([06-may-quet-thiet-ke](06-may-quet-thiet-ke.md) mục 8). Còn lại:
- ~~"Finding của tôi" cho Developer (P1)~~: xong 2026-12-16 (theo account và theo người được giao, xem 00-plan).
- ~~Image `c-scanner/Dockerfile` chưa dựng thử~~: dựng được ngày 2026-12-21 (khoảng 7 phút, context là thư mục gốc `metap-org`); `nuclei` v3.11.1 với 14.633 template, chạy bằng user `scanner`, `waf-scanner` từ chối khởi động khi thiếu `SCANNER_TOKEN`. Chưa chạy một lượt quét đầu–cuối qua `management-service`.
- Kiểm địa chỉ công khai không chặn được DNS rebinding: máy quét cần chạy trong mạng chỉ ra được internet.

Ghi chép lúc rà (trước khi làm):

**Thiếu.**
- **Không có máy quét.** `run` giao job cho `SCANNER_URL`; không đặt thì job đứng ở `queued` kèm ghi chú "No scanner backend is configured". Repo không có
  service quét, `m-deploy` không chạy cái nào. Đặc tả coi DAST engine là "bên thực thi" ([13-screen-api-map](../../management/13-screen-api-map.md)) nhưng
  chưa chọn bên nào.
- **Lịch quét không ai chạy.** `schedule` (cron) được lưu và hiển thị nhưng không có scheduler nào đọc nó; waap không chạy `cron-scheduler` của metap.
- **Ô lịch là chuỗi cron gõ tay và hiện thô** (đặc tả P0: bộ chọn Daily/Weekly/Monthly và hiện "Mỗi thứ 2, 2:00 sáng").
- "Finding của tôi" cho Developer (P1).

## 4. Analytics, alert, incident

**Có.** Bảng event theo zone, dashboard toàn bộ và theo zone qua aggregate của `analytics-api` (ClickHouse); alert policy (ngưỡng theo zone, cửa sổ, kênh),
gửi thử, nhật ký notification; incident theo workflow, gom từ event (`correlate`: cùng zone và IP trong 15 phút), chặn IP nguồn có hạn từ incident, chặn
nhầm (báo và xử lý).

**Thiếu.**
- ~~Đánh giá alert và gom incident không tự chạy~~ (đã có lượt định kỳ trong `management-service`, `SWEEP_INTERVAL_SECONDS`). Ghi chép lúc rà: `waf.alert_policies.evaluate` và `correlate` chỉ là action gọi tay (nút "Đánh giá ngay"); không có vòng lặp
  hay job định kỳ nào trong `management-service`. Đặc tả thuật toán ghi chu kỳ `10s` hoặc `1m`
  ([10-alerting-rules-and-algorithms](../../architecture/05-building-blocks/08-components/10-alerting-rules-and-algorithms.md)).
- ~~Kênh email chỉ ghi log~~: xong 2026-12-20, gửi qua `mail.Mailer` của metap (cần `SMTP_HOST`, `SMTP_FROM`; thiếu thì notification ghi `failed`; `ALERT_EMAIL_DOMAINS` giới hạn miền nhận, bắt buộc đặt khi chạy thật vì người soạn policy tự chọn địa chỉ; gửi thử tối đa 5 lần mỗi giờ mỗi policy).
- ~~Báo chặn nhầm từ trang chặn của edge~~: xong 2026-12-16 (00-plan, UC-61).
- ~~"Nhận việc" nhanh trên incident (P1), bật Under Attack từ incident~~: xong 2026-12-16.
- ~~Incident chưa theo account~~: xong 2026-12-16 (migration 0004); role giữ trong một account thấy incident của các zone trong account đó.

## Đề xuất thứ tự

| # | Việc | Cỡ | Cần quyết trước |
|---|---|---|---|
| 1 | Chạy định kỳ đánh giá alert và gom incident (job trong `management-service`, có khoá để nhiều bản sao không chạy trùng) | nhỏ | chu kỳ (đề xuất 1 phút) |
| 2 | Gửi email cảnh báo bằng `mail.Mailer` của metap | nhỏ | — |
| 3 | Chạy scan theo lịch: cùng vòng job ở mục 1 đọc `schedule` và gọi `run` khi tới giờ | nhỏ | — |
| 4 | Bộ chọn lịch (Daily/Weekly/Monthly/Custom) và hiện lịch dễ đọc trong tab Scans | nhỏ | — |
| 5 | Từ một rule xem event đã khớp (lọc `triggeredBy` ở bảng event) | nhỏ | — |
| 6 | Máy quét thật: một worker `c-scanner` bọc một công cụ mã nguồn mở (OWASP ZAP baseline hoặc nuclei), nhận job và gọi callback sẵn có | vừa đến lớn | **chọn công cụ**, chỗ chạy và giới hạn quét (chỉ domain đã xác minh) |
| 7 | Phiên bản cấu hình và rollback theo quyết định 2026-12-09, cùng UC-47 | lớn | các câu hỏi mở ở 00-plan |

**Tình trạng (2026-12-15, cùng ngày):** mục 1, 3, 4, 5 đã làm. Một lượt định kỳ (`m-management/sweep`, `SWEEP_INTERVAL_SECONDS`, mặc định 60,
0 = tắt) gom incident (incident đang xử lý cũng tính, không mở trùng), đánh giá alert (mỗi zone báo một lần mỗi cửa sổ; `waf.alert_notifications`
thêm `zoneId`, migration 0002) và chạy scan đến lịch; tab Scans có bộ chọn lịch; mỗi rule của zone có nút "Sự kiện" mở tab Events đã lọc theo rule.
Mục 2 cần metap thêm `mail.Mailer.Send` (một hàm gửi chung), nên làm sau bản metap kế tiếp.
Mục 6 xong cùng ngày (waap #135 đến #137): `c-scanner` bọc nuclei, chỉ quét zone đã xác minh, qua edge bằng chữ ký riêng
([06-may-quet-thiet-ke](06-may-quet-thiet-ke.md)).

Mục 1–5 nhỏ, không cần quyết thiết kế, và biến trụ cột 3–4 từ "xem được" thành "tự chạy". Mục 6 là điều kiện để trụ cột 3 có giá trị thật. Mục 7 đã có
danh sách câu hỏi chờ chủ dự án.
