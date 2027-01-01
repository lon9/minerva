-- Adds 'withdrawn' to project_access_requests.status (Phase 12,
-- ADR-0023 task 4/5): the requester themselves may now retract a still-
-- pending request via WithdrawAccessRequest, distinct from an approver's
-- 'rejected' decision (decided_by/decided_at stay NULL for a withdrawal -
-- see ProjectAccessRequestRepository.Withdraw).
ALTER TABLE project_access_requests DROP CONSTRAINT project_access_requests_status_check;
ALTER TABLE project_access_requests ADD CONSTRAINT project_access_requests_status_check
    CHECK (status IN ('pending', 'approved', 'rejected', 'withdrawn'));
