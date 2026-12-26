# Nhắc onboarding và hết hạn claim (UC-28, 2026-12-26)

**Trạng thái: đã làm 2026-12-26** — chủ dự án để tự chọn.

Use case: UC-28 (theo dõi tiến độ onboarding). Đặc tả: F2.7.6 (nhắc khi bỏ dở ở ngày 1, 3, 7), F2.1.8 (huỷ claim chưa xác minh sau
14 ngày, giải phóng domain), BR-22, mục "Khách bỏ dở" của [01-onboarding](../../requirements/03-business-analysis/01-onboarding.md).

## 1. Quyết định

| # | Chủ đề | Chọn | Lý do |
|---|---|---|---|
| D1 | Zone nào được nhắc | Zone `pending` (chưa kích hoạt), tính từ lúc tạo zone | Đúng "bỏ dở onboarding"; zone `active` đã xong, zone đã gỡ không nhắc |
| D2 | Khi nào | Ngày 1, 3, 7 (`model.OnboardingReminderDays`). Phát hiện trễ (ví dụ ngày 5 chưa nhắc lần nào) thì gửi **một** lần và tính luôn các mốc đã qua | Không gửi dồn nhiều thư một lúc |
| D3 | Gửi ai | Người tạo zone (`createdBy` của bản ghi, có từ metap v1.3.0), qua email | Người đang làm onboarding; zone do hệ thống tạo hoặc người tạo đã rời thì không có ai, lượt nhắc vẫn được đánh dấu |
| D4 | Nội dung | Theo bước đang dừng: domain chưa xác minh thì kèm bản ghi TXT `_waf-verify.<apex>` cần thêm và số ngày còn lại; đã xác minh thì nhắc trỏ DNS về edge rồi kích hoạt. Kèm link `PUBLIC_APP_URL/onboarding?zone=<id>` | Người nhận làm được ngay từ email |
| D5 | Hết hạn claim | Ngày 14 mà domain vẫn chưa xác minh: hệ thống **gỡ zone** theo đường gỡ có sẵn (ADR-0055) và báo người tạo | Hostname được giải phóng ngay, domain về `unverified` khi là zone cuối dưới apex; khách vẫn khôi phục được trong 30 ngày, không mất cấu hình đã làm |
| D6 | Zone đã xác minh nhưng chưa kích hoạt | Không hết hạn, chỉ nhắc 3 lần | Claim đã chứng minh; F2.1.8 chỉ nói claim chưa xác minh |
| D7 | Không cấu hình SMTP | Không nhắc và không đánh dấu; hết hạn vẫn chạy (không báo) | Bật mail sau đó thì lượt nhắc còn hạn vẫn được gửi |

## 2. Cách chạy

Một tác vụ của sweep (`onboarding reminders`, mỗi `SWEEP_INTERVAL_SECONDS`, mặc định 60 giây, giữ khoá chung nên nhiều bản sao không
gửi trùng): `m-management/zones/onboarding`. Zone ghi `onboardingReminders` (0 đến 3) và `onboardingRemindedAt` (migration 0017;
client không ghi được). Thư lỗi chỉ ghi log, không gửi lại: lượt sau hoặc hạn 14 ngày vẫn tới.

## 3. Chưa làm

- Ghi nhận traffic thật đầu tiên theo hostname (F2.7.2).
- Gửi cho người giữ DNS khác người tạo zone (KB1-B4); hiện chỉ gửi người tạo.
- Nội dung thư bằng tiếng Anh như email cảnh báo; chưa theo ngôn ngữ người nhận.
