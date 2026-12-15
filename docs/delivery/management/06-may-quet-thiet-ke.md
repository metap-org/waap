# Máy quét lỗ hổng: bản thiết kế (2026-12-15, chờ duyệt)

Bước 6 của [rà khoảng cách v1](05-ra-khoang-cach-v1-2026-12.md): trụ cột 3 (quét lỗ hổng) có entity, nút chạy, lịch và trang finding, nhưng **không có máy
quét**, nên chưa có giá trị thật. Bản này đề xuất cách thêm một máy quét; chưa có dòng mã nào cho nó. Các câu cần chủ dự án quyết ở mục 7.

## 1. Mục tiêu và không mục tiêu

**Mục tiêu.** Một scan job chạy được đầu–cuối: bấm "Chạy ngay" hoặc tới lịch, máy quét quét hostname của zone, finding hiện ở tab Scans và trang Findings,
lần quét sau cập nhật finding cũ thay vì tạo trùng.

**Không mục tiêu (v1).** Quét có xác thực (đăng nhập vào ứng dụng của khách), thử phá hoại (fuzz, DoS, khai thác), quét theo OpenAPI của khách, quét mạng
(cổng, L3/L4), báo cáo PDF.

## 2. Hiện trạng (đọc từ mã)

- `scanning.Service.Run` chuyển job sang `queued` rồi `POST {SCANNER_URL}/scans` với `{scanJobId, zoneId, scanType, callbackPath}`; không đặt
  `SCANNER_URL` thì dừng ở đó.
- Máy quét trả kết quả qua `POST /internal/scan-jobs/{id}/findings` (`{findings: [{severity, category, endpoint, description}], succeeded}`, tối đa 500 mỗi
  lần), gọi như một người dùng đã đăng nhập (service account); finding và chuyển trạng thái job cùng một transaction.
- **Ba chỗ cần sửa trước, không phụ thuộc chọn công cụ:**
  1. **Portal không tạo được scan job:** form gửi `scanType` `passive`/`active`, entity chỉ nhận `quickScan`/`fullScan`/`apiScan` nên bị 400. Đã sửa cùng PR
     của bản thiết kế này.
  2. **Finding không gộp trùng:** mỗi lần quét tạo bản ghi mới, trái với chốt #3 của [08-module-detail-specs](../../management/08-module-detail-specs.md)
     (khoá `(scanJobId, category, endpoint)`: lần sau chỉ cập nhật `lastSeenAt`).
  3. **Lời gọi `POST /scans` không có xác thực, và không mang hostname:** máy quét phải tự đi đọc zone (cần quyền đọc management) và ai trong mạng cũng gọi
     được nó.

## 3. Quyết định đề xuất

| # | Quyết định | Đề xuất | Lý do |
|---|---|---|---|
| D1 | Công cụ | **nuclei** (ProjectDiscovery, MIT), chạy như tiến trình con | Một binary Go, kết quả JSON từng dòng, chọn template theo tag và mức độ, có cờ giới hạn tốc độ; template là file, ghim được theo phiên bản. OWASP ZAP baseline cần Java hoặc image Docker lớn, khó giới hạn hơn và hợp với crawl hơn là kiểm theo danh mục. |
| D2 | Ba loại quét | `quickScan` = template tag `exposure`, `misconfig`, `tech`, `ssl`; `fullScan` = thêm `cve`; `apiScan` = bộ của `fullScan` giới hạn ở template gắn tag `api`. Mọi loại **loại trừ** tag `intrusive`, `dos`, `fuzz`, `bruteforce` | Đúng "không thử phá hoại" ở mục 1; bộ loại trừ cố định trong mã, không do khách chọn. |
| D3 | Chỗ chạy | Service mới **`c-scanner`** (control plane, module gốc như `c-config-distributor`), binary `waf-scanner`, image có nuclei và bộ template ghim phiên bản | Theo quy tắc plane: management không chạy công cụ ngoài; edge không biết gì về nó. |
| D4 | Hợp đồng gửi job | Management gửi thêm `target` (hostname của zone) và chỉ gửi khi **domain của zone đã xác minh**; `POST /scans` có bí mật dùng chung `SCANNER_TOKEN` (`httpx.SecretEqual`) | Máy quét không cần quyền đọc management; chỉ quét nơi khách đã chứng minh sở hữu. |
| D5 | Giới hạn an toàn | Từ chối target phân giải ra địa chỉ không công khai (như `safehttp` của management); tốc độ mặc định 50 req/s, tối đa 10 job cùng lúc, mỗi job tối đa 15 phút (`quickScan`) hoặc 60 phút; quá hạn thì dừng và báo `succeeded: false` | Không biến máy quét thành công cụ tấn công mạng nội bộ hay một đợt DDoS vào khách. |
| D6 | Gộp finding | Trong `SubmitFindings`: tìm finding cùng `(scanJobId, category, endpoint)`; có thì cập nhật `lastSeenAt` (và `severity`, `description` nếu đổi), không thì tạo. Finding khách đã đánh `fixed` mà xuất hiện lại thì mở lại `open` | Chốt #3 của spec; mở lại là điều cần biết nhất ("đã sửa" mà vẫn còn). |
| D7 | Ánh xạ kết quả | `severity` = `info.severity` của nuclei (đã cùng 5 mức); `category` = `template-id`; `endpoint` = `matched-at`; `description` = `info.name` cộng `info.description` | Một template là một loại lỗi; `matched-at` là chỗ cụ thể. |
| D8 | Cập nhật template | Không tự tải template khi chạy (`-duc`, thư mục template ghim trong image); cập nhật bằng cách dựng lại image | Kết quả lặp lại được và không gọi ra ngoài lúc chạy. |

## 4. Luồng

```
management (Run / lịch)  --POST /scans {scanJobId, target, scanType} + SCANNER_TOKEN-->  c-scanner
c-scanner: hàng đợi (tối đa 10) -> nuclei -target https://<hostname> -tags ... -etags intrusive,dos,fuzz,bruteforce -rl 50 -jsonl
c-scanner  --POST /internal/scan-jobs/{id}/findings (API key của service account "scanner", từng lô <= 500)-->  management
```

Máy quét đi qua đường công khai, tức là qua edge của chính zone; quét có thể bị chính WAF chặn hoặc sinh security event (xem Q3).

## 5. Kiểm thử

- Hợp đồng hai phía: test của management kiểm thân `POST /scans` (có `target`, có token, không gửi khi domain chưa xác minh); test của `c-scanner` kiểm
  đọc thân đó và gọi callback đúng dạng.
- `c-scanner` có cổng `Engine` (nuclei thật hoặc bản giả trả JSONL mẫu), nên phần hàng đợi, giới hạn thời gian, chia lô, ánh xạ có test đơn vị không cần
  nuclei.
- Gộp finding: test tích hợp hai lần nộp cùng finding cho ra một bản ghi, `lastSeenAt` tăng; finding `fixed` xuất hiện lại thành `open`.
- Một lần chạy thật với nuclei trong CI là tuỳ chọn (cần mạng và một target thử dựng trong compose).

## 6. Kế hoạch PR

1. **management:** gộp finding (D6), mở lại finding đã sửa, hợp đồng `POST /scans` thêm `target` và token, chỉ gửi khi domain đã xác minh (D4).
2. **`c-scanner` khung:** HTTP `/scans` có token, hàng đợi có giới hạn, cổng `Engine` với bản giả, gọi callback theo lô, giới hạn thời gian; chạy trong
   compose với bản giả.
3. **Engine nuclei:** chạy tiến trình con với bộ tag của D2, loại trừ cố định, kiểm địa chỉ công khai (D5), Dockerfile ghim nuclei và template (D8).
4. **Tài liệu và portal:** hướng dẫn tạo service account "scanner", biến môi trường, cập nhật 00-plan và báo cáo rà khoảng cách.

## 7. Câu cần chủ dự án quyết (đề xuất ở đầu mỗi dòng)

- **Q1.** Dùng nuclei (D1)? **Đề xuất: có.** Lựa chọn khác: OWASP ZAP baseline (crawl rồi kiểm thụ động, nặng hơn).
- **Q2.** Chỉ quét domain đã xác minh (D4)? **Đề xuất: có**, là điều kiện pháp lý và an toàn tối thiểu.
- **Q3.** Máy quét đi qua edge của zone (bị chính WAF chặn, sinh event), hay vào thẳng origin? **Đề xuất: qua edge, và edge bỏ qua (không chặn, không ghi
  event) request có chữ ký của máy quét** (header ký bằng khoá chung giữa control và edge). Lựa chọn khác: vào thẳng origin (thấy lỗ hổng của origin
  nhưng bỏ qua những gì WAF đang chặn, và cần origin chấp nhận IP máy quét).
- **Q4.** `apiScan` trong v1 dùng bộ template gắn tag `api` (D2), hay để sau tới khi có quét theo OpenAPI? **Đề xuất: bộ tag `api` cho v1.**
- **Q5.** Giới hạn mặc định (D5: 50 req/s, 10 job cùng lúc, 15/60 phút)? **Đề xuất: như trên**, đổi được bằng biến môi trường của `c-scanner`.
