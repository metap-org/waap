# Domain theo account: thiết kế (2026-12-23)

**Trạng thái: đã chốt 2026-12-23** — chủ dự án để tự chọn; Q1 đến Q4 theo đề xuất, ghi ở
[ADR-0057](../../architecture/09-adr/0057-domain-per-account.md).

Use case: UC-21 (xác minh domain), UC-20 (tạo zone, onboarding). Đặc tả: KB1-K5 (cùng org đã xác minh apex thì subdomain không
cần xác minh lại), KB1-K6 (zone sang org khác phải xác minh lại), KB1-H3 (chủ mới không thừa hưởng của chủ cũ), F2.1.13
(**DomainClaim**) trong [01-onboarding](../../requirements/03-business-analysis/01-onboarding.md) và
[01-functional-decomposition](../../requirements/01-functional-decomposition.md). Trong waap, org của đặc tả là account.

## 1. Vấn đề

`waf.domains` có một dòng cho mỗi apex, **dùng chung cho mọi account**: không có `accountId`, không có scope, `apexDomain` unique.
Hai hậu quả, cùng một gốc:

1. **Khách không tự onboard được.** Người chỉ có vai trò trong phạm vi một account (đúng là khách hàng) không đọc, không tạo được
   domain nào (entity không có scope binding nên không vai trò theo phạm vi nào phủ được). Tạo zone cần tạo hoặc đọc domain của apex,
   nên trả **403**. Đã kiểm trên Postgres: admin của một account tạo zone `x.<apex mới>` bị 403, liệt kê domain ra 0 dòng. Hiện chỉ
   vai trò toàn hệ thống (vận hành) tạo được zone.
2. **Account thừa hưởng xác minh của account khác.** Zone mới dưới apex đã xác minh nhận luôn `verified` (`zone.assignDomain`), bất
   kể ai đã xác minh. Vận hành tạo zone cho account B dưới apex account A đã chứng minh thì zone của B được coi là đã xác minh, kích
   hoạt được. Bấm xác minh lại cũng lan sang zone của mọi account dưới apex đó. Trái KB1-K6 và KB1-H3.

## 2. Hiện trạng

- `waf.domains`: `apexDomain` (unique), `verificationToken`, `verificationMethod`, `verificationStatus`. Không scope.
- `zone.domainFor`: tìm domain theo apex với quyền của người gọi; không có thì tạo. `zone.assignDomain` chép `verified` sang zone.
- `domain.Verify`: kiểm TXT hoặc file với token của domain, đánh dấu domain và lan `verificationStatus` sang mọi zone có `domainId`.
- Gỡ zone (ADR-0055 D3): zone cuối (của mọi account) dưới apex bị gỡ thì domain về `unverified`.
- Máy quét chỉ quét zone đã xác minh; xuất dữ liệu (UC-80) gồm domain người xuất được thấy.

## 3. Quyết định đề xuất

| # | Chủ đề | Đề xuất | Lý do |
|---|---|---|---|
| D1 | Domain thuộc account | `waf.domains` thêm `accountId` (server ghi, chỉ khi tạo) và scope `account` như zone. Một dòng cho mỗi (account, apex): trường `claimKey` = `<accountId>/<apex>` do server ghi, unique; `apexDomain` thôi unique | Đúng "DomainClaim" của F2.1.13; scope làm vai trò theo account phủ được domain của account đó |
| D2 | Zone nhận domain | `domainFor` tìm domain theo (apex, account của zone); không có thì tạo, cả hai dưới danh nghĩa hệ thống (đây là hệ quả của việc tạo zone, quyền tạo zone trong account đó đã được kiểm). Zone chỉ nhận `verified` từ domain của chính account | Sửa lỗi 1 (khách tạo được zone) và lỗi 2 (không thừa hưởng chéo account) |
| D3 | Xác minh | Mỗi account có token riêng cho cùng apex; xác minh lan sang zone của domain đó, tức chỉ zone cùng account. KB1-K5 vẫn đúng: subdomain mới cùng account không phải xác minh lại | Mỗi account tự chứng minh |
| D4 | Hai account cùng apex | Được phép: mỗi account chứng minh riêng (ví dụ công ty có hai account cho hai bộ phận, hoặc domain đổi chủ). Hostname vẫn unique toàn hệ thống: một hostname chỉ một zone phục vụ. Account đã xác minh trước không bị đặt lại khi account sau xác minh | Không ai mất bảo vệ vì người khác chứng minh; đổi chủ thật được phát hiện bằng kiểm lại định kỳ (F2.1.13, chưa làm, ngoài phạm vi) |
| D5 | Quyền | Domain không tạo trực tiếp từ client (giữ như hiện: chỉ qua tạo zone). Đọc và `verifyDns` theo quyền trên domain trong account (scope); persona hiện có cấp quyền domain trong phạm vi account như zone | Khách tự xác minh được domain của mình, không thấy domain account khác |
| D6 | Dữ liệu cũ | Migration dữ liệu: mỗi domain cũ giao cho account của zone cũ nhất dưới nó (giữ trạng thái xác minh và token). Mỗi account khác có zone dưới apex đó nhận dòng domain mới `unverified`, token mới; zone của nó trỏ sang và `verificationStatus` về `unverified` (zone đang chạy vẫn chạy: cổng xác minh chỉ áp khi kích hoạt). Domain không có zone nào giao cho account `default` | Không đoán ai đã chứng minh; chỉ người có bằng chứng sớm nhất giữ, người còn lại xác minh lại (KB1-K6) |
| D7 | Gỡ zone | ADR-0055 D3 thành theo account: gỡ zone cuối của account dưới apex thì domain của account đó về `unverified` | Tự nhiên theo D1 (đã tính theo `domainId`) |
| D8 | Portal | Không đổi luồng: bước xác minh ở onboarding đọc domain của zone; bảng domain (nếu có) tự thu về domain của account | Scope làm phần còn lại |

## 4. Dữ liệu

- `waf.domains`: `accountId` (ref `waf.accounts`, index), `claimKey` (string, unique, server ghi). `apexDomain` bỏ unique, giữ index.
  Scope `account` qua `accountId`. List view thêm filter `accountId`.
- Migration management: cột và index do `migrate generate`; bước dữ liệu (D6) viết tay trong cùng thư mục migration, có `.down.sql`
  không đảo được dữ liệu (ghi rõ).

## 5. Luồng

```
khách (admin account B) tạo zone shop.example.com
  -> domainFor(apex example.com, account B): chưa có -> tạo domain (B, example.com, token mới, unverified)
  -> zone pending, chưa xác minh (dù account A đã xác minh example.com)
khách đặt TXT _waf-verify với token của B -> verifyDns -> domain của B verified -> zone của B verified
zone khác của B dưới example.com -> nhận verified ngay (KB1-K5)
```

## 6. Kiểm thử

- **Management:** admin trong phạm vi account tạo được zone (hồi quy lỗi 1, integration); zone của B dưới apex A đã xác minh vẫn
  `unverified` (lỗi 2); xác minh của B không lan sang zone của A và ngược lại; hai account cùng apex có hai token; người của B không
  thấy domain của A; `claimKey` không do client ghi; migration dữ liệu trên bộ dữ liệu có hai account chung apex, domain không zone.
- **Portal:** typecheck, lint; chủ dự án kiểm onboarding bằng tài khoản khách trên trình duyệt.

## 7. Kế hoạch PR

1. **Management:** entity, migration (cột và dữ liệu), `domainFor`, `assignDomain`, quyền persona, test (gồm integration với vai trò
   theo account).
2. **Portal:** chỉ khi kiểm thấy cần (D8).

## 8. Tiến độ

**Management xong (một PR):**

- `waf.domains`: `accountId` (scope `account`), `claimKey` (unique), `apexDomain` thôi unique; filter `accountId`, `claimKey`
  (migration `0014_domain_per_account`).
- Dữ liệu cũ (D6): migration viết tay `0015_domain_per_account_data` (một transaction): domain giao cho account của zone cũ nhất còn
  sống; account khác nhận domain mới `unverified`, zone của họ trỏ sang và về `unverified`; domain không zone giao account `default`
  (tạo nếu chưa có); mọi domain có `claimKey`. `.down.sql` không đảo được dữ liệu. Test trên Postgres với dữ liệu kiểu cũ.
- Tạo zone: chọn account trước, rồi tìm hoặc tạo domain theo `claimKey` dưới danh nghĩa hệ thống (`zone.ClaimKey`); chỉ thừa hưởng
  `verified` của domain cùng account.
- Client không tạo domain (`domain.Service.Create` trả 400); `accountId`, `claimKey` của domain và `accountId` của zone không đổi được
  (chuyển zone sang account khác là UC-82, chưa làm, cần xác minh lại).
- Test integration: admin chỉ có vai trò trong account tạo được zone (trước là 403), chỉ thấy domain của account mình, không thừa
  hưởng xác minh của account khác.
- Portal: không đổi (không có chỗ tạo domain; bước xác minh đọc domain của zone).

## 9. Câu hỏi đã chốt (đều theo đề xuất)

- **Q1.** Domain thuộc từng account, một dòng cho mỗi (account, apex) (D1)? **Đề xuất: có.** Cách khác: giữ một dòng mỗi apex, gắn
  một account sở hữu duy nhất, account khác không được tạo zone dưới apex đó (chặt hơn, nhưng công ty có nhiều account bị chặn).
- **Q2.** Hai account cùng apex cùng tồn tại, account sau xác minh không đặt lại account trước (D4)? **Đề xuất: có.** Cách khác:
  người xác minh sau thắng, account trước về `unverified` (đúng hơn khi đổi chủ, nhưng mở đường cho một account làm account kia mất
  trạng thái chỉ bằng cách đặt một TXT, ví dụ nhân viên cũ còn quyền DNS).
- **Q3.** Dữ liệu cũ: account của zone cũ nhất giữ domain, các account khác xác minh lại (D6)? **Đề xuất: có.**
- **Q4.** Tạo và đọc domain khi tạo zone dưới danh nghĩa hệ thống (D2), không cấp cho khách quyền tạo domain trực tiếp? **Đề xuất:
  có.**
