-- group_members is a polymorphic association (member_type discriminates
-- user/service_account/group), so member_id intentionally has no single FK
-- target. group_id does have an FK since it always points at groups(id).
-- Cycle prevention for member_type='group' rows is enforced in application
-- code before insert (pkg/rbac.WouldCreateCycle), not by a DB constraint.
CREATE TABLE group_members (
    group_id UUID NOT NULL REFERENCES groups (id),
    member_type TEXT NOT NULL CHECK (member_type IN ('user', 'service_account', 'group')),
    member_id UUID NOT NULL,
    PRIMARY KEY (group_id, member_type, member_id)
);

CREATE INDEX idx_group_members_member ON group_members (member_type, member_id);
