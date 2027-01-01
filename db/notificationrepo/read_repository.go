package notificationrepo

import (
	"context"
	"fmt"
	"time"
)

// ReadRepository writes notification_reads rows. Design doc 5章: a row
// exists only once a recipient has actually read that event - no row is
// pre-created for the unread state.
type ReadRepository struct {
	db querier
}

func NewReadRepository(db querier) *ReadRepository {
	return &ReadRepository{db: db}
}

// MarkRead records that recipientID has read eventID at readAt. It is
// idempotent: marking an already-read event again leaves the original
// read_at untouched, so MarkAsRead/MarkAllAsRead (Phase 5) can call this
// freely without checking read state first.
func (r *ReadRepository) MarkRead(ctx context.Context, recipientID, eventID string, readAt time.Time) error {
	_, err := r.db.Exec(ctx,
		`INSERT INTO notification_reads (recipient_id, notification_event_id, read_at)
		 VALUES ($1, $2, $3)
		 ON CONFLICT DO NOTHING`,
		recipientID, eventID, readAt,
	)
	if err != nil {
		return fmt.Errorf("notificationrepo: mark read: %w", err)
	}
	return nil
}

// MarkAllRead marks every currently-unread event visible to recipientID as
// read at readAt (design doc 7章 MarkAllAsRead), reusing List/CountUnread's
// visibilityPredicate so it can never create a read row for an event the
// recipient cannot see. It returns the number of rows newly inserted -
// already-read events are skipped by ON CONFLICT DO NOTHING and not
// recounted, so a repeated call reports 0 rather than the full unread count.
func (r *ReadRepository) MarkAllRead(ctx context.Context, recipientID string, readAt time.Time) (int64, error) {
	tag, err := r.db.Exec(ctx, `
		INSERT INTO notification_reads (recipient_id, notification_event_id, read_at)
		SELECT $1, e.id, $2
		FROM notification_events e
		LEFT JOIN notification_reads nr_read
		  ON nr_read.notification_event_id = e.id AND nr_read.recipient_id = $1
		WHERE nr_read.read_at IS NULL AND `+visibilityPredicate+`
		ON CONFLICT DO NOTHING`,
		recipientID, readAt,
	)
	if err != nil {
		return 0, fmt.Errorf("notificationrepo: mark all read: %w", err)
	}
	return tag.RowsAffected(), nil
}
