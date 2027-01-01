DROP TABLE template_publications;
DELETE FROM templates WHERE project_id IS NULL;
DROP INDEX templates_common_name_key;
ALTER TABLE templates ALTER COLUMN project_id SET NOT NULL;
