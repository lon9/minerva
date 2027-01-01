package auditchrepo

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
)

// ErrExportRangeRequired is returned by ListForExport without an upper bound.
// The archive job always reads up to a watermark; an unbounded read would
// export rows the safety margin has not yet made stable (4.5節).
var ErrExportRangeRequired = errors.New("auditchrepo: export range upper bound (Through) is required")

// ExportCursor is the keyset position after the last event of an export page:
// the next page holds events strictly after (RecordedAt, ID).
type ExportCursor struct {
	RecordedAt time.Time
	ID         string
}

// ExportFilter selects one project's events for the archive job by
// recorded_at, the writer-acceptance time, in the half-open range
// (After, Through]. After is the previous run's watermark (zero for the first
// run); Through is the new watermark. PageSize is clamped like List's.
type ExportFilter struct {
	ProjectID string
	After     time.Time
	Through   time.Time
	Cursor    *ExportCursor
	PageSize  int
}

// ExportPage is one page of ListForExport results, oldest recorded first. Next
// is nil on the last page.
type ExportPage struct {
	Events []Event
	Next   *ExportCursor
}

// ListForExport returns one page of the project's events with recorded_at in
// (After, Through], oldest first, as keyset pagination over (recorded_at, id).
// recorded_at, not occurred_at, is the export axis because it is monotonic per
// writer: a client-claimed occurred_at can be days old, so a window over it
// could never be closed (4.5節).
//
// Physical duplicates of one id are collapsed like List does, keeping the
// earliest recorded copy. A resend accepted in a later window than its
// original is therefore exported once per window; consumers deduplicate on id.
func (r *EventRepository) ListForExport(ctx context.Context, f ExportFilter) (ExportPage, error) {
	if f.ProjectID == "" {
		return ExportPage{}, ErrProjectIDRequired
	}
	if f.Through.IsZero() {
		return ExportPage{}, ErrExportRangeRequired
	}
	if f.Cursor != nil && len(f.Cursor.ID) != eventIDLength {
		return ExportPage{}, fmt.Errorf("%w: id must be %d characters", ErrInvalidCursor, eventIDLength)
	}
	pageSize := clampPageSize(f.PageSize)

	ctx, span := otel.Tracer(otelTracerName).Start(ctx, "auditchrepo.EventRepository.ListForExport", trace.WithSpanKind(trace.SpanKindClient))
	var err error
	defer func() { endSpan(span, err) }()

	query, args := buildExportQuery(f, pageSize+1) // one extra row tells whether a next page exists
	rows, queryErr := r.conn.Query(ctx, query, args...)
	if queryErr != nil {
		err = fmt.Errorf("auditchrepo: list events for export: %w", queryErr)
		return ExportPage{}, err
	}
	defer rows.Close()

	events := make([]Event, 0, pageSize+1)
	for rows.Next() {
		e, scanErr := scanEvent(rows)
		if scanErr != nil {
			err = scanErr
			return ExportPage{}, err
		}
		events = append(events, e)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		err = fmt.Errorf("auditchrepo: list events for export: %w", rowsErr)
		return ExportPage{}, err
	}

	if len(events) <= pageSize {
		return ExportPage{Events: events}, nil
	}
	events = events[:pageSize]
	last := events[pageSize-1]
	return ExportPage{Events: events, Next: &ExportCursor{RecordedAt: last.RecordedAt, ID: last.ID}}, nil
}

// buildExportQuery mirrors buildListQuery's conventions: every value is a
// server-side parameter, times are DateNamed at millisecond scale, and the
// limit is an int written into the SQL text.
func buildExportQuery(f ExportFilter, limit int) (string, []any) {
	conds := []string{
		"project_id = {project_id:String}",
		"recorded_at <= {through:DateTime64(3)}",
	}
	args := []any{
		clickhouse.Named("project_id", f.ProjectID),
		clickhouse.DateNamed("through", f.Through, clickhouse.MilliSeconds),
	}
	if !f.After.IsZero() {
		conds = append(conds, "recorded_at > {after:DateTime64(3)}")
		args = append(args, clickhouse.DateNamed("after", f.After, clickhouse.MilliSeconds))
	}
	if f.Cursor != nil {
		conds = append(conds, "(recorded_at, id) > ({cursor_time:DateTime64(3)}, {cursor_id:String})")
		args = append(args,
			clickhouse.DateNamed("cursor_time", f.Cursor.RecordedAt, clickhouse.MilliSeconds),
			clickhouse.Named("cursor_id", f.Cursor.ID))
	}

	query := `SELECT ` + selectColumns + ` FROM audit.audit_events
		WHERE ` + strings.Join(conds, " AND ") + `
		ORDER BY recorded_at ASC, id ASC
		LIMIT 1 BY id
		LIMIT ` + strconv.Itoa(limit)
	return query, args
}
