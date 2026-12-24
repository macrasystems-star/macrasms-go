# Changelog

## 1.1.0 (2026-12-24)

- Scheduled messages: `Schedule()`, `Scheduled()`, `ListScheduled()`, `CancelScheduled()` and `ErrConflict`. A scheduled send returns `scheduled`, `schedule_id` and `send_at`; its message ids appear once it goes out.
- New error for HTTP 409 (cancelling a scheduled message that already went out).
- Fully backward compatible: existing `send` calls behave as before.

## 1.0.0 (2026-11-20)

- First release: send, balance, message status, SMS part counting, typed errors.
