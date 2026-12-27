# ADR-0059: Nhóm zone để phân quyền, tính lúc nhận diện người gọi

- Trạng thái: **Chấp nhận** (2026-12-27)
- Liên quan: UC-34, UC-07, F1.2.2, FR-1-05, F2.5.1, FR-2-15, OQ-1, [thiết kế 17-nhom-zone](../../delivery/management/17-nhom-zone.md),
  ADR-0057, ADR-0058

## Bối cảnh

Vai trò gán được cho toàn hệ thống hoặc trong một account. Account có nhiều website do nhiều đội phụ trách cần cấp nhỏ hơn: nhóm zone và
từng zone. Mọi bản ghi con (rule, change request, finding, incident) đã theo account bằng cách chép `accountId`.

## Quyết định

1. **Một zone thuộc nhiều nhất một nhóm** (`waf.zone_groups`, thuộc một account).
2. **Không chép nhóm lên bản ghi con.** Mỗi request, vai trò trên nhóm được mở ra thành vai trò trên từng zone đang ở trong nhóm
   (`app.Options.ScopedRoles` của metap). Bản ghi đi theo zone (rule) khai scope `zone` theo `zoneId`; bản ghi ở lại account cũ khi chuyển
   zone (scan, finding, incident, phiên bản cấu hình, change request) khai scope `zone_history` theo `zoneKey` = `<accountId>/<zoneId>`, để
   account mới không đọc được lịch sử của account cũ. Đổi nhóm sửa một trường của zone và có hiệu lực ở request kế tiếp.
3. **Vai trò `admin` trên nhóm hay zone không có tác dụng**: xoá, chuyển zone và SSO là việc của account.
4. **Đổi nhóm của zone là quyền của account**, qua action, không phải quyền sửa zone.
5. **Rule chung không hiện nội dung** với người chỉ có quyền ở nhóm hoặc zone, chỉ hiện số lượng.

## Phương án đã cân nhắc

| Phương án | Nhận xét |
|---|---|
| **Mở vai trò lúc nhận diện (chọn)** | Một truy vấn có index mỗi request của người có vai trò trên nhóm; không có dữ liệu chép để lệch |
| Chép `zoneGroupId` lên mọi bản ghi con | Đổi nhóm phải ghi lại mọi finding, incident, phiên bản cấu hình; xung đột với người đang sửa |
| Zone thuộc nhiều nhóm | Khó trả lời ai vào được zone; kế thừa policy (F5.1.7) cần một cấp cha |
| Phân quyền theo tag | Ai sửa được tag thì tự cấp được quyền |

## Hệ quả

- Danh sách zone nằm trong câu truy vấn và token đọc event, nên có trần 200 zone mỗi nhóm.
- Người đã có vai trò ở nhóm bị SSO của account từ chối ở lần liên kết đầu tiên: đăng nhập SSO trước, gán nhóm sau.
- Admin account tự gán người vào account, nhóm và zone của mình (`zonegroup.Roles.Parent`, metap roadmap 134).
