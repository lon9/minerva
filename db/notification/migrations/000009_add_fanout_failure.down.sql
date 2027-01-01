ALTER TABLE notification_events
    DROP COLUMN fanout_failure,
    DROP COLUMN fanout_failed_at;
