# c-scanner (`waf-scanner`)

Máy quét lỗ hổng của control plane. Thiết kế và các quyết định: `docs/delivery/management/06-may-quet-thiet-ke.md`.

- `POST /scans`: management gửi một job (`scanJobId`, `zoneId`, `scanType`, `target`, `callbackPath`), kèm
  `Authorization: Bearer <SCANNER_TOKEN>`. Job hợp lệ thì vào hàng đợi và được trả 202 ngay.
  - Sai token: 401.
  - Job không đúng như management gửi (target không phải hostname trần, `callbackPath` không trỏ đúng job): 400.
  - Job đã trong hàng đợi hoặc đang chạy: 409.
  - Hàng đợi đầy hoặc service đang dừng: 503.
- Mỗi worker chạy một job trong giới hạn thời gian của nó. Kết quả gửi về `MANAGEMENT_URL + callbackPath` theo lô tối đa 500
  finding, dưới danh nghĩa service account có API key `SCANNER_API_KEY`. Các lô giữa có `"more": true`; lô cuối báo
  `succeeded`.
- Khi dừng, job đang chạy báo thất bại và job còn trong hàng đợi báo bỏ, để không job nào nằm mãi ở `queued`.
- Chỉ import `metap/pkg/kit`, `metap/pkg/config` và `model` (depguard `scanner-kit-only`).

| Biến | Mặc định | Ý nghĩa |
|---|---|---|
| `SCANNER_TOKEN` | bắt buộc | Bí mật dùng chung với management |
| `SCANNER_API_KEY` | bắt buộc | API key `mk_...` của service account có vai trò `scanner` |
| `MANAGEMENT_URL` | `http://localhost:3000` | Nơi gửi kết quả |
| `SCANNER_ENGINE` | bắt buộc | `fixed`: không báo finding nào (phát triển). Engine nuclei đến ở PR 3 |
| `SCAN_WORKERS` | 10 | Số job chạy cùng lúc |
| `SCAN_QUEUE_SIZE` | 100 | Số job được chờ |
| `QUICK_SCAN_TIMEOUT_SECONDS` | 900 | Giới hạn của `quickScan` |
| `SCAN_TIMEOUT_SECONDS` | 3600 | Giới hạn của `fullScan` và `apiScan` |
| `HOST`, `PORT` | `0.0.0.0`, 4200 | Địa chỉ nghe |
