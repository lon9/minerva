package notificationrepo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/secretbox"
)

const (
	uniqueViolation = "23505"
	// Both unique indexes are partial (PROJECT and PLATFORM scopes), so a
	// duplicate name surfaces as one of these two index names.
	destinationProjectNameIndex  = "notification_destinations_project_name_idx"
	destinationPlatformNameIndex = "notification_destinations_platform_name_idx"
)

var (
	// ErrDestinationNotFound reports a destination ID that does not exist.
	ErrDestinationNotFound = errors.New("notificationrepo: destination not found")
	// ErrDestinationNameTaken reports a name already used in the same scope
	// (the same Project, or the platform).
	ErrDestinationNameTaken = errors.New("notificationrepo: destination name already in use")
)

// Destination mirrors one notification_destinations row (ADR-0135). The
// webhook URL is kept only as Sealed (pkg/secretbox); WebhookHost and
// WebhookFingerprint are the non-secret parts shown to users.
type Destination struct {
	ID        string
	Scope     string // PLATFORM or PROJECT
	ProjectID *string
	Channel   string // SLACK or DISCORD
	Name      string

	Sealed             secretbox.Sealed
	WebhookHost        string
	WebhookFingerprint string

	// EventTypePrefixes empty means every event type.
	EventTypePrefixes []string
	MinSeverity       string
	Enabled           bool
	DisabledReason    string

	ConsecutiveFailures int
	LastSentAt          *time.Time
	CreatedBy           string
	CreateTime          time.Time
	UpdateTime          time.Time
}

type DestinationRepository struct {
	db querier
}

func NewDestinationRepository(db querier) *DestinationRepository {
	return &DestinationRepository{db: db}
}

const destinationColumns = `id, scope, project_id, channel, name,
	webhook_ciphertext, webhook_nonce, webhook_key_id, webhook_host, webhook_fingerprint,
	event_type_prefixes, min_severity, enabled, disabled_reason,
	consecutive_failures, last_sent_at, created_by, create_time, update_time`

// Create inserts d. An empty MinSeverity defaults to INFO and nil
// EventTypePrefixes to none (every event type). A name already used in the
// same scope returns ErrDestinationNameTaken.
func (r *DestinationRepository) Create(ctx context.Context, d Destination) error {
	if d.MinSeverity == "" {
		d.MinSeverity = defaultSeverity
	}
	if d.EventTypePrefixes == nil {
		d.EventTypePrefixes = []string{}
	}
	_, err := r.db.Exec(ctx, `
		INSERT INTO notification_destinations (
			id, scope, project_id, channel, name,
			webhook_ciphertext, webhook_nonce, webhook_key_id, webhook_host, webhook_fingerprint,
			event_type_prefixes, min_severity, enabled, disabled_reason, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		d.ID, d.Scope, d.ProjectID, d.Channel, d.Name,
		d.Sealed.Ciphertext, d.Sealed.Nonce, d.Sealed.KeyID, d.WebhookHost, d.WebhookFingerprint,
		d.EventTypePrefixes, d.MinSeverity, d.Enabled, d.DisabledReason, d.CreatedBy)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation &&
		(pgErr.ConstraintName == destinationProjectNameIndex || pgErr.ConstraintName == destinationPlatformNameIndex) {
		return ErrDestinationNameTaken
	}
	if err != nil {
		return fmt.Errorf("notificationrepo: create destination: %w", err)
	}
	return nil
}

// Get returns the destination with id, or ErrDestinationNotFound.
func (r *DestinationRepository) Get(ctx context.Context, id string) (Destination, error) {
	rows, err := r.db.Query(ctx, `SELECT `+destinationColumns+` FROM notification_destinations WHERE id = $1`, id)
	if err != nil {
		return Destination{}, fmt.Errorf("notificationrepo: get destination: %w", err)
	}
	d, err := pgx.CollectOneRow(rows, scanDestination)
	if errors.Is(err, pgx.ErrNoRows) {
		return Destination{}, ErrDestinationNotFound
	}
	if err != nil {
		return Destination{}, fmt.Errorf("notificationrepo: get destination: %w", err)
	}
	return d, nil
}

// ListByProject returns a Project's destinations, oldest first.
func (r *DestinationRepository) ListByProject(ctx context.Context, projectID string) ([]Destination, error) {
	return r.list(ctx, `WHERE scope = 'PROJECT' AND project_id = $1`, projectID)
}

// ListPlatform returns the platform (Operator) destinations, oldest first.
func (r *DestinationRepository) ListPlatform(ctx context.Context) ([]Destination, error) {
	return r.list(ctx, `WHERE scope = 'PLATFORM'`)
}

func (r *DestinationRepository) list(ctx context.Context, where string, args ...any) ([]Destination, error) {
	rows, err := r.db.Query(ctx,
		`SELECT `+destinationColumns+` FROM notification_destinations `+where+` ORDER BY create_time, id`, args...)
	if err != nil {
		return nil, fmt.Errorf("notificationrepo: list destinations: %w", err)
	}
	out, err := pgx.CollectRows(rows, scanDestination)
	if err != nil {
		return nil, fmt.Errorf("notificationrepo: list destinations: %w", err)
	}
	return out, nil
}

// Update replaces the mutable fields of the destination with d.ID: name, the
// sealed webhook (and its host / fingerprint), the filters, and the enabled
// state with its failure bookkeeping. Scope, project, channel and creator never
// change. An unknown id returns ErrDestinationNotFound; a name already used in
// the same scope returns ErrDestinationNameTaken. The write happens only while the row still has
// the name, webhook, filters and enabled state of expected (etag.ErrMismatch
// otherwise), so the caller's etag check and this write are one atomic step.
func (r *DestinationRepository) Update(ctx context.Context, d, expected Destination) error {
	if d.EventTypePrefixes == nil {
		d.EventTypePrefixes = []string{}
	}
	expectedPrefixes := expected.EventTypePrefixes
	if expectedPrefixes == nil {
		expectedPrefixes = []string{}
	}
	tag, err := r.db.Exec(ctx, `
		UPDATE notification_destinations SET
			name = $2,
			webhook_ciphertext = $3, webhook_nonce = $4, webhook_key_id = $5,
			webhook_host = $6, webhook_fingerprint = $7,
			event_type_prefixes = $8, min_severity = $9,
			enabled = $10, disabled_reason = $11, consecutive_failures = $12,
			update_time = now()
		WHERE id = $1 AND name = $13 AND webhook_nonce = $14
		  AND event_type_prefixes = $15 AND min_severity = $16 AND enabled = $17`,
		d.ID, d.Name,
		d.Sealed.Ciphertext, d.Sealed.Nonce, d.Sealed.KeyID,
		d.WebhookHost, d.WebhookFingerprint,
		d.EventTypePrefixes, d.MinSeverity,
		d.Enabled, d.DisabledReason, d.ConsecutiveFailures,
		expected.Name, expected.Sealed.Nonce, expectedPrefixes, expected.MinSeverity, expected.Enabled)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation &&
		(pgErr.ConstraintName == destinationProjectNameIndex || pgErr.ConstraintName == destinationPlatformNameIndex) {
		return ErrDestinationNameTaken
	}
	if err != nil {
		return fmt.Errorf("notificationrepo: update destination: %w", err)
	}
	if tag.RowsAffected() == 0 {
		if _, err := r.Get(ctx, d.ID); err != nil {
			return err
		}
		return etag.ErrMismatch
	}
	return nil
}

// Delete removes the destination and, through the foreign key, its
// deliveries. Deleting an unknown id returns ErrDestinationNotFound.
func (r *DestinationRepository) Delete(ctx context.Context, id string) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM notification_destinations WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("notificationrepo: delete destination: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrDestinationNotFound
	}
	return nil
}

func scanDestination(row pgx.CollectableRow) (Destination, error) {
	var d Destination
	err := row.Scan(destinationScanTargets(&d)...)
	return d, err
}

// destinationScanTargets lists the scan destinations in destinationColumns order, so a
// query that joins a destination to other columns can scan it as part of a longer row.
func destinationScanTargets(d *Destination) []any {
	return []any{&d.ID, &d.Scope, &d.ProjectID, &d.Channel, &d.Name,
		&d.Sealed.Ciphertext, &d.Sealed.Nonce, &d.Sealed.KeyID, &d.WebhookHost, &d.WebhookFingerprint,
		&d.EventTypePrefixes, &d.MinSeverity, &d.Enabled, &d.DisabledReason,
		&d.ConsecutiveFailures, &d.LastSentAt, &d.CreatedBy, &d.CreateTime, &d.UpdateTime}
}
