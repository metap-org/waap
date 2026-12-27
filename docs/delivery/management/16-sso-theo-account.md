# SSO theo account (UC-90, 2026-12-27)

**Trạng thái: đã làm 2026-12-27.** Dựa trên SSO nhiều kết nối của metap 1.4.0 (roadmap 133 trong `../metap-docs`).

Use case: UC-90 (cấu hình SSO theo domain email, bắt buộc SSO). Trước đây workspace chỉ có một kết nối OIDC và một kết nối SAML,
do operator cấu hình. Giờ mỗi account tự cấu hình nhà cung cấp định danh của mình.

## 1. Quyết định

| # | Chủ đề | Chọn | Lý do |
|---|---|---|---|
| D1 | Ai cấu hình | Admin của account (vai trò `admin` giữ trong scope `account`) cấu hình kết nối của account mình, ở `/accounts/{id}/sso`; operator thấy mọi kết nối ở Workspace › SSO | metap 1.4.0: kết nối có scope do admin của scope đó quản lý; kết nối của scope khác trả 404 với họ |
| D2 | Vai trò cấp ra | Kết nối của account chỉ cấp vai trò **trong account đó**, không bao giờ `admin` | Một account không tự cấp quyền ngoài phạm vi của mình |
| D3 | Người có quyền ngoài account | Kết nối của account không liên kết người có vai trò toàn workspace, vai trò ở account khác hoặc là owner (403) | Admin account A không chiếm được tài khoản của người thuộc account B qua IdP của mình |
| D4 | Domain | Mỗi domain thuộc một kết nối và phải chứng minh bằng TXT; domain đã được kết nối khác giải phóng thì phải chứng minh lại | Không thừa hưởng bằng chứng của account khác (cùng nguyên tắc với ADR-0057) |
| D5 | Bắt buộc SSO | Bật theo từng kết nối, chỉ owner workspace bật được; áp cho địa chỉ thuộc domain đã xác minh của kết nối | Theo metap; owner giữ đường vào bằng mật khẩu (OQ-65) |
| D6 | Số kết nối | Tối đa 3 kết nối mỗi account (`sso.MaxConnectionsPerScope`) | Giới hạn của metap |

## 2. Giao diện

- Trang **Account**: nút **SSO** trên mỗi account đang mở, dẫn tới `/accounts/{id}/sso` (`SsoConnectionsPanel` của platform-ui với
  `scope = account`).
- **Workspace › SSO** (operator): danh sách mọi kết nối, ô "Thuộc về" chọn toàn workspace hoặc một account (`ssoScopes`).
- Nút chỉ hiện với admin workspace và admin của chính account đó, theo `scopedRoles` của `/auth/me` (metap sau 1.4.0). Với metap 1.4.0,
  chưa trả `scopedRoles`, nút vẫn hiện cho mọi người. Ai mở thẳng trang mà không có quyền thì thấy lỗi quyền từ server.

## 3. Chưa làm

- Admin account chưa chắc đọc được danh sách vai trò (`/admin/roles`) và trạng thái owner: khi bị từ chối thì ô chọn vai trò trống và
  "Bắt buộc SSO" bị khoá.
- Đăng xuất một lần (SLO) và assertion SAML mã hoá (như trước).
