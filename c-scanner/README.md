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
- **Engine nuclei:**
  - Chạy `nuclei` như tiến trình con, mỗi job một tiến trình.
  - Template theo loại quét (D2): `quickScan` dùng `exposure,misconfig,tech,ssl`, `fullScan` thêm `cve`, `apiScan` dùng `api`.
  - Luôn loại các tag `intrusive,dos,fuzz,bruteforce`.
  - Tắt kiểm cập nhật (`-duc`) và interactsh (`-ni`): ngoài target, máy quét không gọi đi đâu.
  - Ánh xạ kết quả (D7): `category` là `template-id`, thêm `:matcher-name` khi có (ví dụ `tech-detect:nginx`, để mỗi
    công nghệ là một finding); `endpoint` là `matched-at`.
- **Kiểm địa chỉ trước khi quét (D5):** target phải phân giải ra toàn địa chỉ công khai, không thì job thất bại. nuclei tự
  phân giải lại, nên tên miền đổi bản ghi giữa hai lần phân giải (DNS rebinding) không bị chặn chỉ bằng bước này. Hãy chạy
  máy quét trong mạng chỉ ra được internet.
- **Image:** `c-scanner/Dockerfile` ghim nuclei `v3.11.1` và nuclei-templates `v10.5.4` (D8). Muốn cập nhật thì đổi hai
  `ARG` đó rồi dựng lại image.
- Chỉ import `metap/pkg/kit`, `metap/pkg/config` và `model` (depguard `scanner-kit-only`).

| Biến | Mặc định | Ý nghĩa |
|---|---|---|
| `SCANNER_TOKEN` | bắt buộc | Bí mật dùng chung với management |
| `SCANNER_API_KEY` | bắt buộc | API key `mk_...` của service account có vai trò `scanner` |
| `MANAGEMENT_URL` | `http://localhost:3000` | Nơi gửi kết quả |
| `SCANNER_ENGINE` | `nuclei` | `nuclei`, hoặc `fixed` (không báo finding nào, dùng khi phát triển) |
| `NUCLEI_BINARY` | `nuclei` | File chạy nuclei; phải có khi engine là `nuclei` |
| `NUCLEI_TEMPLATES` | `/opt/nuclei-templates` | Thư mục template đã ghim phiên bản |
| `SCAN_RATE_LIMIT` | 50 | Số request mỗi giây vào target |
| `SCANNER_BYPASS_KEY` | trống | Khoá ký pass qua edge (`contracts/scannerpass`); trống thì máy quét đi qua WAF như mọi khách |
| `SCANNER_ALLOW_PRIVATE_TARGETS` | `false` | Cho quét địa chỉ không công khai; chỉ dùng khi phát triển |
| `SCAN_WORKERS` | 10 | Số job chạy cùng lúc |
| `SCAN_QUEUE_SIZE` | 100 | Số job được chờ |
| `QUICK_SCAN_TIMEOUT_SECONDS` | 900 | Giới hạn của `quickScan` |
| `SCAN_TIMEOUT_SECONDS` | 3600 | Giới hạn của `fullScan` và `apiScan` |
| `HOST`, `PORT` | `0.0.0.0`, 4200 | Địa chỉ nghe |
