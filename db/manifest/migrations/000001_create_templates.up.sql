-- manifest-service-design.md。登録したテンプレート(ADR-0179)。適用の結果や状態は持たない。

CREATE TABLE templates (
    template_id    TEXT        PRIMARY KEY,
    -- UUID型なのは、表記の揺れでProject削除が取りこぼすのを防ぐため。
    project_id     UUID        NOT NULL,
    name           TEXT        NOT NULL,
    description    TEXT        NOT NULL DEFAULT '',
    -- 版の採番用。
    latest_version INTEGER     NOT NULL CHECK (latest_version > 0),
    created_by     TEXT        NOT NULL,
    create_time    TIMESTAMPTZ NOT NULL DEFAULT now(),
    update_time    TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT templates_project_name_key UNIQUE (project_id, name)
);

-- 一覧のkeyset(project内をtemplate_id順)。
CREATE INDEX templates_project_idx ON templates (project_id, template_id);

-- 版は不変。
CREATE TABLE template_versions (
    template_id TEXT        NOT NULL REFERENCES templates (template_id) ON DELETE CASCADE,
    version     INTEGER     NOT NULL CHECK (version > 0),
    parameters  JSONB       NOT NULL,
    manifest    TEXT        NOT NULL,
    created_by  TEXT        NOT NULL,
    create_time TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (template_id, version)
);

-- 削除されたProject。後始末の後に作成が届いても、残さない。
CREATE TABLE deleted_projects (
    project_id  UUID        PRIMARY KEY,
    delete_time TIMESTAMPTZ NOT NULL DEFAULT now()
);
