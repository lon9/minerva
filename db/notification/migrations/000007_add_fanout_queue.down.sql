DROP INDEX notification_events_fanout_pending_idx;
ALTER TABLE notification_events
    DROP COLUMN stored_at,
    DROP COLUMN fanout_lease_until,
    DROP COLUMN fanout_pending;
