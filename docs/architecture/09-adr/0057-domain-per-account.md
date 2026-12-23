# ADR-0057: Domain thuộc từng account

- Trạng thái: **Chấp nhận** (2026-12-23)
- Liên quan: UC-20, UC-21, KB1-K5, KB1-K6, KB1-H3, F2.1.13 (DomainClaim), [thiết kế 12-domain-theo-account](../../delivery/management/12-domain-theo-account.md), ADR-0055

## Bối cảnh

`waf.domains` có một dòng cho mỗi apex, dùng chung mọi account, không có `accountId`, không có scope. Hậu quả: người chỉ có vai trò
trong một account (khách) không đọc hay tạo được domain nên tạo zone bị 403; và zone của account này nhận trạng thái "đã xác minh" từ
bằng chứng account khác đưa ra (trái KB1-K6, KB1-H3).

## Quyết định

1. **Một domain cho mỗi (account, apex)**: `waf.domains.accountId` (server ghi khi tạo) và scope `account`; `claimKey` =
   `<accountId>/<apex>` do server ghi, unique; `apexDomain` thôi unique.
2. **Zone nhận domain của chính account**: tìm hoặc tạo domain theo (apex, account của zone) dưới danh nghĩa hệ thống (quyền tạo zone
   trong account đã được kiểm); zone chỉ thừa hưởng `verified` của domain cùng account (KB1-K5 vẫn đúng).
3. **Mỗi account chứng minh bằng token riêng**; xác minh chỉ lan sang zone của domain đó, tức cùng account.
4. **Hai account cùng apex cùng tồn tại**; account xác minh sau không đặt lại account trước. Đổi chủ thật được phát hiện bằng kiểm lại
   định kỳ (F2.1.13, chưa làm). Hostname vẫn unique toàn hệ thống.
5. **Client không tạo domain trực tiếp**, cũng không ghi `accountId`, `claimKey`; đọc và `verifyDns` theo quyền trong account.
6. **Dữ liệu cũ**: mỗi domain cũ giao cho account của zone cũ nhất dưới nó, giữ trạng thái và token; mỗi account khác có zone dưới
   apex đó nhận domain mới `unverified`, token mới, zone của nó trỏ sang và về `unverified` (zone đang chạy vẫn chạy). Domain không có
   zone giao cho account `default`.
7. Gỡ zone (ADR-0055 D3) đặt lại domain khi gỡ zone cuối **của account** dưới apex (theo `domainId`, không đổi mã).

## Phương án đã cân nhắc

| Phương án | Nhận xét |
|---|---|
| **Một domain mỗi (account, apex) (chọn)** | Đúng DomainClaim của đặc tả; scope theo account có sẵn trong metap |
| Một domain mỗi apex, một account sở hữu duy nhất | Chặt hơn, nhưng công ty có nhiều account bị chặn tạo zone dưới apex của mình |
| Người xác minh sau thắng, account trước về `unverified` | Đúng hơn khi đổi chủ, nhưng ai còn quyền sửa DNS (nhân viên cũ) làm account kia mất trạng thái được |
| Cấp quyền domain toàn hệ thống cho khách | Khách thấy domain và token của mọi account |

## Hệ quả

- Khách (vai trò trong account) tự onboard được.
- Sau migration, account không phải người xác minh đầu tiên của một apex phải xác minh lại; zone đang chạy của họ không bị dừng.
- Migration dữ liệu không đảo được (bản `.down.sql` chỉ bỏ cột).
