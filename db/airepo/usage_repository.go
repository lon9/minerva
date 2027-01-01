package airepo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrInvalidUsage is returned by Add for a negative delta.
var ErrInvalidUsage = errors.New("airepo: invalid usage delta")

// UsageKey identifies one ai_usage_daily row apart from its date.
type UsageKey struct {
	CredentialID string
	ProjectID    string
	Feature      string
}

// UsageDelta is what one model call adds to a day's row.
type UsageDelta struct {
	InputTokens  int64
	OutputTokens int64
	Requests     int64
}

// DailyUsage is one ai_usage_daily row. Date is midnight UTC.
type DailyUsage struct {
	UsageKey
	Date         time.Time
	InputTokens  int64
	OutputTokens int64
	Requests     int64
}

// UsageRepository reads and writes ai_usage_daily. Days are UTC dates.
type UsageRepository struct {
	db *pgxpool.Pool
}

// NewUsageRepository returns a repository backed by db.
func NewUsageRepository(db *pgxpool.Pool) *UsageRepository {
	return &UsageRepository{db: db}
}

// usageDate truncates t to its UTC calendar day.
func usageDate(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Add accumulates delta into the row for key on the UTC day of at, creating it
// when absent. The upsert is atomic, so concurrent runs never lose updates.
func (r *UsageRepository) Add(ctx context.Context, key UsageKey, at time.Time, delta UsageDelta) error {
	if delta.InputTokens < 0 || delta.OutputTokens < 0 || delta.Requests < 0 {
		return ErrInvalidUsage
	}
	_, err := r.db.Exec(ctx, `
		INSERT INTO ai_usage_daily (credential_id, project_id, usage_date, feature,
			input_tokens, output_tokens, requests)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (credential_id, project_id, usage_date, feature) DO UPDATE SET
			input_tokens  = ai_usage_daily.input_tokens  + EXCLUDED.input_tokens,
			output_tokens = ai_usage_daily.output_tokens + EXCLUDED.output_tokens,
			requests      = ai_usage_daily.requests      + EXCLUDED.requests`,
		key.CredentialID, key.ProjectID, usageDate(at), key.Feature,
		delta.InputTokens, delta.OutputTokens, delta.Requests)
	if err != nil {
		return fmt.Errorf("airepo: add usage: %w", err)
	}
	return nil
}

// DayTokens returns the input+output tokens a credential used on the UTC day of
// at, across all projects and features. It is what the daily limits compare to.
func (r *UsageRepository) DayTokens(ctx context.Context, credentialID string, at time.Time) (int64, error) {
	var total int64
	err := r.db.QueryRow(ctx, `
		SELECT COALESCE(SUM(input_tokens + output_tokens), 0)::bigint
		FROM ai_usage_daily WHERE credential_id = $1 AND usage_date = $2`,
		credentialID, usageDate(at)).Scan(&total)
	if err != nil {
		return 0, fmt.Errorf("airepo: day tokens: %w", err)
	}
	return total, nil
}

// ListByProject returns the project's rows for the UTC days from..to inclusive,
// ordered by date then credential and feature.
func (r *UsageRepository) ListByProject(ctx context.Context, projectID string, from, to time.Time) ([]DailyUsage, error) {
	rows, err := r.db.Query(ctx, `
		SELECT credential_id::text, project_id::text, feature, usage_date,
			input_tokens, output_tokens, requests
		FROM ai_usage_daily
		WHERE project_id = $1 AND usage_date BETWEEN $2 AND $3
		ORDER BY usage_date, credential_id, feature`,
		projectID, usageDate(from), usageDate(to))
	if err != nil {
		return nil, fmt.Errorf("airepo: list usage: %w", err)
	}
	defer rows.Close()
	var out []DailyUsage
	for rows.Next() {
		var u DailyUsage
		if err := rows.Scan(&u.CredentialID, &u.ProjectID, &u.Feature, &u.Date,
			&u.InputTokens, &u.OutputTokens, &u.Requests); err != nil {
			return nil, fmt.Errorf("airepo: scan usage: %w", err)
		}
		u.Date = usageDate(u.Date)
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("airepo: list usage: %w", err)
	}
	return out, nil
}
