package notificationrepo

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
)

const (
	// foreignKeyViolation is Postgres's SQLSTATE for a violated FOREIGN KEY.
	foreignKeyViolation = "23503"
	// recipientsEventFK is notification_recipients' foreign key to
	// notification_events (Postgres's default <table>_<column>_fkey name).
	recipientsEventFK = "notification_recipients_notification_event_id_fkey"
)

// isForeignKeyViolation reports whether err is any violated FOREIGN KEY.
func isForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolation
}

// isEventDeleted reports whether err is notification_recipients' foreign key
// to notification_events being violated, i.e. the event was deleted.
func isEventDeleted(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolation && pgErr.ConstraintName == recipientsEventFK
}

// RecipientRepository writes notification_recipients rows: fan-out results
// for PROJECT/OPERATOR scopes only (design doc 4章/5章). PRINCIPAL and
// GLOBAL scopes never call this - they are resolved directly by
// EventRepository.List instead.
type RecipientRepository struct {
	db querier
}

func NewRecipientRepository(db querier) *RecipientRepository {
	return &RecipientRepository{db: db}
}

// AddRecipients inserts one notification_recipients row per recipientID for
// eventID. It is idempotent - a (event, recipient) pair already present is
// silently skipped - so a retried fan-out (Phase 4) never fails on a partial
// retry.
//
// An event that no longer exists is not an error: fan-out resolves recipients
// (IAM round trips) after the event was stored, and the Project deletion
// cascade may have removed it in between. There is then nothing to add, and
// failing would only make the sender resend a batch that can never succeed.
func (r *RecipientRepository) AddRecipients(ctx context.Context, eventID string, recipientIDs []string) error {
	if len(recipientIDs) == 0 {
		return nil
	}
	_, err := r.db.Exec(ctx,
		`INSERT INTO notification_recipients (notification_event_id, recipient_id)
		 SELECT $1, unnest($2::text[])
		 ON CONFLICT DO NOTHING`,
		eventID, recipientIDs,
	)
	if isEventDeleted(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("notificationrepo: add recipients: %w", err)
	}
	return nil
}
