-- 再試行しても直らないfan-outの打ち切り。ワーカーは、IAMがInvalidArgumentを返した
-- イベントと、保存(stored_at)から24時間を過ぎてもPermissionDeniedのままの
-- イベントを fanout_pending = false にして、時刻と理由を残す。行は消さないので、原因を
-- 直した後に fanout_pending = true に戻せば再処理できる。
ALTER TABLE notification_events
    ADD COLUMN fanout_failed_at TIMESTAMPTZ,
    ADD COLUMN fanout_failure   TEXT;
