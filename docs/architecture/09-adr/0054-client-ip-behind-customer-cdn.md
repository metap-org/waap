# ADR-0054: IP client khi zone đứng sau CDN của khách: dải tin cậy theo zone, preset do vận hành giữ

- Trạng thái: **Chấp nhận** (2026-12-22)
- Liên quan: UC-25, F2.2.5, F3.1.4, FR-2-07, FR-3-14, BR-31, [ADR-0035](0035-cdn-and-dns-strategy.md) (phương án B),
  [thiết kế 10-nguon-ip-client](../../delivery/management/10-nguon-ip-client.md)

## Bối cảnh

Khi khách đặt CDN riêng trước edge, mọi request đến edge từ địa chỉ của CDN. Edge lấy địa chỉ kết nối làm IP client, nên rate limit,
DDoS budget, IP list, rule theo IP, event và incident đều áp lên địa chỉ CDN. CDN có ghi IP thật vào header, nhưng ai cũng gửi được
header đó. Edge hiện chỉ tin `CLIENT_IP_HEADER` từ `TRUSTED_PROXIES` cho cả node (hạ tầng của chính edge), không theo zone. ADR-0035
nói từ chối traffic không đến từ CDN; BR-31 nói dùng IP TCP.

## Quyết định

1. **Cấu hình theo zone**: `clientIpSource` (`direct` mặc định, `cdn`), `cdnProvider` (`cloudflare`, `fastly`, `cloudfront`,
   `custom`), `clientIpHeader` (trống thì theo nhà cung cấp), `trustedRanges` (dải khách khai thêm), `cdnOnly`. Năm trường là cài đặt
   traffic: đi qua kiểm soát thay đổi, rollback khôi phục.
2. **Dải của nhà cung cấp là cấu hình vận hành** trong management (`cdn_presets`), zone chỉ lưu tên; control lấy preset qua
   management và gộp lúc biên dịch. Đổi dải là sửa một file, mọi zone nhận ở lần resync kế.
3. **Preset v1: Cloudflare, Fastly, CloudFront.** Akamai (Site Shield, dải riêng theo khách) và CDN khác dùng `custom`.
4. **Edge giải IP hai bước**: qua proxy của hạ tầng edge như hiện nay, rồi nếu địa chỉ đã kết nối thuộc dải tin cậy của zone thì đọc
   header của zone (`X-Forwarded-For` từ phải sang, bỏ qua mọi địa chỉ tin cậy; header khác chỉ nhận đúng một giá trị là IP). Còn
   lại dùng địa chỉ kết nối (BR-31). Rule-set schema 7 (`CompiledZone.clientIp`); triển khai edge trước control.
5. **`cdnOnly`, mặc định tắt**: bật thì request không đến từ dải CDN nhận 403 kèm Ray ID và một event (`triggeredBy=cdnOnly`). Khớp
   cả BR-31 (mặc định) lẫn ADR-0035 (khi bật).
6. **Kiểm lúc lưu**: header hợp lệ và không phải header nhạy cảm; dải là CIDR công khai, không rộng hơn /8 (IPv4) hay /16 (IPv6),
   tối đa 200 mục; `custom` phải có dải.
7. **Action `clientIpCheck`** cho biết tỉ lệ event 24 giờ qua còn mang địa chỉ CDN, để phát hiện header hay dải khai sai.
8. **Phần TLS của UC-25 ngoài v1.**

## Phương án đã cân nhắc

| Phương án | Nhận xét |
|---|---|
| **Preset do vận hành giữ trong management (chọn)** | Đổi dải một chỗ, không phát hành lại phần mềm |
| Dải nhúng sẵn trong mã control | Đổi dải phải phát hành lại control |
| Khách tự khai toàn bộ dải | Dễ thiếu dải, dải cũ không ai cập nhật |
| Luôn từ chối request không qua CDN | Đúng ADR-0035 nhưng khai thiếu dải là sập site |
| Không có `cdnOnly` | Bỏ ý của ADR-0035; origin vẫn nhận được request đi vòng CDN qua edge |
| Cho dải bất kỳ | Dải rộng hay dải riêng biến header thành thứ ai cũng giả được |
