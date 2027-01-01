ALTER TABLE notification_events ADD COLUMN severity TEXT NOT NULL DEFAULT 'INFO' CHECK (severity IN ('INFO', 'WARNING', 'ERROR'));
