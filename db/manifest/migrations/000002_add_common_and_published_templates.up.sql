-- 共通テンプレートと組織内公開(ADR-0179 decision 5)。

-- project_idがNULLの行は共通テンプレート。持ち主はPlatform。
ALTER TABLE templates ALTER COLUMN project_id DROP NOT NULL;
CREATE UNIQUE INDEX templates_common_name_key ON templates (name) WHERE project_id IS NULL;

-- 公開は版を固定する。テンプレートごとに1件で、公開し直すと置き換わる。
-- organization_idは公開した時点の値。
CREATE TABLE template_publications (
    template_id     TEXT        PRIMARY KEY REFERENCES templates (template_id) ON DELETE CASCADE,
    organization_id UUID        NOT NULL,
    version         INTEGER     NOT NULL,
    published_by    TEXT        NOT NULL,
    publish_time    TIMESTAMPTZ NOT NULL DEFAULT now(),
    FOREIGN KEY (template_id, version) REFERENCES template_versions (template_id, version) ON DELETE CASCADE
);

CREATE INDEX template_publications_organization_idx ON template_publications (organization_id, template_id);
