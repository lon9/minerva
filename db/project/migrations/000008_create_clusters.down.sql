DROP INDEX IF EXISTS projects_cluster_id_idx;
DROP TABLE project_quotas;
ALTER TABLE projects DROP COLUMN cluster_id;
DROP TABLE clusters;
