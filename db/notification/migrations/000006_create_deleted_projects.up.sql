-- Projectの削除カスケード(ADR-0074, OnProjectDeleted)が通知を消した後に、
-- 遅れて届いたingestや送信元の再送が、消えた通知を復活させないための墓石。
-- OnProjectDeletedが1行書き、CreateBatchがこのProjectのイベントを保存せず捨てる。
-- project_idはUUIDで再利用されないため、行は永続でよい(削除したProject1件に1行)。
CREATE TABLE deleted_projects (
    project_id TEXT PRIMARY KEY,
    deleted_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
