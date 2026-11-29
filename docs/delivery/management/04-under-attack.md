# Chế độ Under Attack (UC-50)

> Chủ dự án chốt bốn điểm ngày 2026-11-29: proof-of-work; quyền theo quyền sửa firewall rule của zone; bắt buộc hạn tự tắt; áp dụng cả khi zone ở chế độ `monitor`.
> Quyết định nền: [ADR-0008](../../architecture/09-adr/0008-under-attack-mode.md), BR-6 (kênh khẩn).

## Hành vi

| Việc | Cách làm |
|---|---|
| Bật | Action `enableUnderAttack` trên zone, `hours` từ 1 đến 72, mặc định 2. Bật lại khi đang bật thì đổi giờ kết thúc |
| Tắt | Action `disableUnderAttack`. Đang tắt thì không ghi gì |
| Ai được làm | Người được sửa firewall rule **của zone đó**: vai trò toàn tenant, hoặc vai trò trong account của zone. Không cần quyền sửa zone |
| Duyệt | Không, kể cả khi account bật `review` hay `fourEyes`. Mỗi lần bật, tắt đều ghi audit |
| Điều kiện | Chỉ zone `active` (`409 zone_not_active` nếu khác) |
| Lưu | `waf.zones.underAttackUntil`. Client không ghi được trường này qua CRUD hay change request |

## Ở edge

1. Request khớp một mục **danh sách IP** thì được quyết theo mục đó (cho đi hoặc chặn), không bị challenge.
2. Request còn lại phải có clearance, không thì nhận challenge và một security event `triggeredBy = underAttack`.
3. Có clearance **không có nghĩa là được cho qua**: rule và DDoS policy vẫn áp dụng sau đó. Rule `allow` không phải ngoại lệ của Under Attack.
4. Zone `monitor` vẫn challenge thật. Zone không `active` thì không áp dụng.
5. Edge tự so giờ kết thúc, nên chế độ tắt đúng hạn kể cả khi control-plane đang sập.

## Challenge

Áp dụng cho **mọi** hành động `challenge` (rule, DDoS policy, Under Attack). Trước đây trang challenge gửi cookie clearance ngay trong response rồi tự tải lại, nên client chỉ cần giữ cookie và gửi lại là qua.

- Trang chứa một câu đố có chữ ký (zone, IP, hạn 2 phút, độ khó). JavaScript tìm `n` sao cho SHA-256 của `câu đố:n` bắt đầu bằng đủ số bit 0, đặt lời giải vào cookie `<cookie>_pow` rồi tải lại.
- Edge kiểm lời giải, rồi mới cấp cookie clearance (HMAC-SHA256, gắn với zone và IP, mặc định 30 phút). Không lưu trạng thái ở server.
- Độ khó: `CHALLENGE_DIFFICULTY`, mặc định 16 bit, trong khoảng 8 đến 24. Mỗi bit gấp đôi công.
- Trang mang SHA-256 riêng vì `crypto.subtle` chỉ có trên HTTPS.

**Giới hạn:** proof-of-work chỉ buộc client tốn CPU, không chứng minh đó là người. Script biết giải và trình duyệt tự động vẫn qua. Một clearance dùng lại được cho tới khi hết hạn; DDoS policy vẫn giới hạn client đó.

## Triển khai

Rule-set lên **schema 4**. Thứ tự:

1. `analytics-api` (nhận `triggeredBy = underAttack`).
2. **Edge.** Edge cũ từ chối rule-set schema 4 và giữ cấu hình cũ, tức mọi thay đổi policy sẽ không tới được nó cho đến khi nâng cấp. Challenge đang dở và cookie clearance cũ mất hiệu lực: người truy cập bị challenge lại một lần.
3. `migrate up` (migration `0003_under_attack_until`) rồi management-service.
4. control-plane.

Chạy nhiều node edge phải đặt chung `CLEARANCE_SECRET`. Nếu không, lời giải gửi sang node khác bị từ chối và người truy cập bị challenge lặp.

## Chưa làm

- Thời gian lan truyền: edge tải cấu hình mỗi 10 giây (`REFRESH_INTERVAL_SECONDS`), nên **chưa đạt** mục tiêu ≤ 5 giây của ADR-0008 với cấu hình mặc định. Chưa đo trên toàn đường đi.
- API client, webhook, bot không chạy JavaScript bị challenge; ngoại lệ mới có theo danh sách IP, chưa theo path hay API key.
- Request `POST` bị challenge không tự gửi lại.
- Bật từ incident (UC-67), nhà cung cấp bật hộ khách (FR-12-06), thông báo cho khách, tự bật theo detection.
- Thứ tự pipeline **lệch BR-32, BR-28** (có từ trước): edge chạy DDoS policy sau cùng, chỉ khi không rule nào khớp. Vì vậy request đang bị Under Attack challenge cũng chưa được tính vào ngưỡng DDoS.
