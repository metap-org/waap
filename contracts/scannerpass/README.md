# Hợp đồng `scannerpass`: chữ ký cho request của máy quét

Máy quét (`c-scanner`) đi qua edge của zone. Mỗi request của nó mang header `X-Waf-Scanner`; edge thấy chữ ký hợp lệ thì
không chặn và không ghi security event (`docs/delivery/management/06-may-quet-thiet-ke.md`, Q3).

- **Giá trị header:** `v1.<expiry>.<mac>`.
  - `expiry` là thời điểm Unix tính bằng giây.
  - `mac` là base64url không padding của `HMAC-SHA256(key, "v1|<host>|<expiry>")`.
  - `host` viết thường và không có port.
- **Điều kiện edge nhận chữ ký:**
  - Chữ ký đúng cho hostname của chính request và chưa hết hạn.
  - Hạn không quá `MaxTTL` (2 giờ) tính từ hiện tại.
  - Edge thử từng khoá trong `SCANNER_BYPASS_KEYS`.
- **Ở hai phía:**
  - Máy quét ký bằng `SCANNER_BYPASS_KEY`, hạn bằng giới hạn thời gian của job cộng 5 phút.
  - Edge luôn xoá header này trước khi chuyển request tới origin.

Khoá này mở WAF của mọi zone, nên chỉ máy quét và edge giữ nó; management không giữ. Đổi khoá theo thứ tự:

1. Thêm khoá mới vào đầu `SCANNER_BYPASS_KEYS` của edge.
2. Đổi `SCANNER_BYPASS_KEY` của máy quét sang khoá mới.
3. Bỏ khoá cũ khỏi edge.

`vectors.json` ghim định dạng: `e-edge/scannerpass` (bên kiểm) và `c-scanner/scan` (bên ký) cùng test với các vector đó. Đổi
định dạng thì đổi cả hai phía và tăng `v1`.
