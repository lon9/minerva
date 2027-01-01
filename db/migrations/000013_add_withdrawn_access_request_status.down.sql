ALTER TABLE project_access_requests DROP CONSTRAINT project_access_requests_status_check;
ALTER TABLE project_access_requests ADD CONSTRAINT project_access_requests_status_check
    CHECK (status IN ('pending', 'approved', 'rejected'));
