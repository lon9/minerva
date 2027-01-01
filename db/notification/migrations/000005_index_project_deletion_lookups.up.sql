-- Project削除のカスケード(ADR-0074, OnProjectDeleted)が使う検索の索引。
-- 索引がないと、削除のたびに(リトライ=ポーリングのたびにも)全表を走査する。

-- project_idでそのProjectのイベントを引く。project_idを持たないイベント
-- (PRINCIPAL/GLOBAL/OPERATOR)は対象外なので、部分索引にして肥大を避ける。
CREATE INDEX notification_events_project_id_idx
    ON notification_events (project_id)
    WHERE project_id IS NOT NULL;

-- 主キーは(recipient_id, notification_event_id)の順で、イベント削除時の
-- 外部キー検査とカスケード削除が必要とするnotification_event_id起点の検索には
-- 使えない。
CREATE INDEX notification_reads_event_id_idx
    ON notification_reads (notification_event_id);
