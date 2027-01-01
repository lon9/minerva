package auditchrepo

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/lon9/minerva/pkg/apipage"
)

// otelTracerName is this package's OTel instrumentation scope. ClickHouse has
// no auto-instrumentation the way pgx/gRPC/Connect do (pkg/observability's
// design doc), so EventRepository starts its own client spans around every
// ClickHouse round trip - otherwise this would be the one untraced hop in an
// otherwise fully-instrumented ingest/query RPC. otel.Tracer(otelTracerName)
// is called fresh at each call site rather than cached at package load,
// because a cached Tracer would keep pointing at whichever TracerProvider was
// global the first time it was vended (see pkg/authz's identical note on
// otel.SetTracerProvider's one-time-delegation behavior).
const otelTracerName = "github.com/lon9/minerva/db/auditchrepo"

// endSpan records err on span (if non-nil) before ending it, so every
// ClickHouse call this package makes shows up-or-failed in traces the same
// way otelgrpc/otelconnect/otelpgx mark theirs.
func endSpan(span trace.Span, err error) {
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	span.End()
}

// conn is the slice of driver.Conn the repository needs. It deliberately has
// no Exec: the repository can prepare insert batches and run SELECTs, and
// nothing else (audit-log-design.md 4.4節).
type conn interface {
	PrepareBatch(ctx context.Context, query string, opts ...driver.PrepareBatchOption) (driver.Batch, error)
	Query(ctx context.Context, query string, args ...any) (driver.Rows, error)
}

// recorded_at is left out of the insert column list so ClickHouse applies its
// DEFAULT now64(3): it is the writer-acceptance time (4.1節).
const insertSQL = `INSERT INTO audit.audit_events
	(id, project_id, occurred_at, actor_type, actor_id, action, resource_type,
	 resource_id, outcome, retention_class, source_service, trace_id, request_id, metadata)`

const selectColumns = `id, project_id, occurred_at, recorded_at, actor_type, actor_id, action,
	resource_type, resource_id, outcome, retention_class, source_service, trace_id, request_id, metadata`

const dedupTokenSetting = "insert_deduplication_token"

type EventRepository struct {
	conn conn
}

// NewEventRepository wraps a ClickHouse connection. Production passes the
// least-privilege runtime user (INSERT/SELECT only), opened with
// auditch.Open.
func NewEventRepository(c conn) *EventRepository {
	return &EventRepository{conn: c}
}

// BatchInsert writes events as one native-protocol batch. dedupToken makes a
// retry of the same batch land once (ClickHouse insert-time deduplication);
// the caller must derive it deterministically from the batch content, because
// ClickHouse trusts the token, not the rows: reusing one token for a different
// batch silently drops that batch (audit-log-design.md 4.1節, ADR-0044).
//
// The batch is validated up front and is all-or-nothing. An empty batch is a
// no-op. The connection's own settings (insert_quorum) are honoured.
func (r *EventRepository) BatchInsert(ctx context.Context, events []Event, dedupToken string) error {
	if len(events) == 0 {
		return nil
	}
	if dedupToken == "" {
		return ErrDedupTokenRequired
	}
	for i, e := range events {
		if err := validateEvent(e); err != nil {
			return fmt.Errorf("%w: event %d: %v", ErrInvalidEvent, i, err)
		}
	}

	ctx, span := otel.Tracer(otelTracerName).Start(ctx, "auditchrepo.EventRepository.BatchInsert",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.Int("minerva.audit.batch_size", len(events))),
	)
	var err error
	defer func() { endSpan(span, err) }()

	batchCtx := clickhouse.Context(ctx, clickhouse.WithSettings(clickhouse.Settings{dedupTokenSetting: dedupToken}))
	batch, prepareErr := r.conn.PrepareBatch(batchCtx, insertSQL)
	if prepareErr != nil {
		err = fmt.Errorf("auditchrepo: prepare batch: %w", prepareErr)
		return err
	}
	for _, e := range events {
		if appendErr := batch.Append(e.ID, e.ProjectID, e.OccurredAt.UTC(), e.ActorType, e.ActorID, e.Action,
			e.ResourceType, e.ResourceID, e.Outcome, e.RetentionClass, e.SourceService,
			e.TraceID, e.RequestID, e.Metadata); appendErr != nil {
			_ = batch.Abort()
			err = fmt.Errorf("auditchrepo: append event %s: %w", e.ID, appendErr)
			return err
		}
	}
	if sendErr := batch.Send(); sendErr != nil {
		err = fmt.Errorf("auditchrepo: send batch: %w", sendErr)
		return err
	}
	return nil
}

func validateEvent(e Event) error {
	switch {
	case len(e.ID) != eventIDLength:
		return fmt.Errorf("id must be %d characters, got %d", eventIDLength, len(e.ID))
	case e.ProjectID == "":
		return errors.New("project_id is required")
	case e.OccurredAt.IsZero():
		return errors.New("occurred_at is required")
	case e.RetentionClass == "":
		return errors.New("retention_class is required (it is part of the partition key)")
	}
	return nil
}

// List returns one page of the project's events, newest first, as keyset
// pagination over (occurred_at, id). Physical duplicates (an event resent
// under a different dedup token, before a merge collapses it) are hidden with
// LIMIT 1 BY id, applied before the page LIMIT so pages stay full
// (audit-log-design.md 4.1節, ADR-0044 冪等性(c)).
//
// Duplicates are matched on id alone. A resend keeps its occurred_at, so both
// copies sort together and sit on the same side of any cursor.
func (r *EventRepository) List(ctx context.Context, f ListFilter) (Page, error) {
	if f.ProjectID == "" {
		return Page{}, ErrProjectIDRequired
	}
	if f.Cursor != nil && len(f.Cursor.ID) != eventIDLength {
		return Page{}, fmt.Errorf("%w: id must be %d characters", ErrInvalidCursor, eventIDLength)
	}
	pageSize := clampPageSize(f.PageSize)
	query, args := buildListQuery(f, pageSize+1) // one extra row tells whether a next page exists

	ctx, span := otel.Tracer(otelTracerName).Start(ctx, "auditchrepo.EventRepository.List", trace.WithSpanKind(trace.SpanKindClient))
	var err error
	defer func() { endSpan(span, err) }()

	rows, queryErr := r.conn.Query(ctx, query, args...)
	if queryErr != nil {
		err = fmt.Errorf("auditchrepo: list events: %w", queryErr)
		return Page{}, err
	}
	defer rows.Close()

	events := make([]Event, 0, pageSize+1)
	for rows.Next() {
		e, scanErr := scanEvent(rows)
		if scanErr != nil {
			err = scanErr
			return Page{}, err
		}
		events = append(events, e)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		err = fmt.Errorf("auditchrepo: list events: %w", rowsErr)
		return Page{}, err
	}

	if len(events) <= pageSize {
		return Page{Events: events}, nil
	}
	events = events[:pageSize]
	last := events[pageSize-1]
	return Page{Events: events, Next: &Cursor{OccurredAt: last.OccurredAt, ID: last.ID}}, nil
}

// Get returns the event with the given id inside projectID. An event of any
// other project is reported as ErrNotFound, so its existence is not disclosed.
func (r *EventRepository) Get(ctx context.Context, projectID, id string) (Event, error) {
	if projectID == "" {
		return Event{}, ErrProjectIDRequired
	}

	ctx, span := otel.Tracer(otelTracerName).Start(ctx, "auditchrepo.EventRepository.Get", trace.WithSpanKind(trace.SpanKindClient))
	var err error
	defer func() { endSpan(span, err) }()

	rows, queryErr := r.conn.Query(ctx,
		`SELECT `+selectColumns+` FROM audit.audit_events
		 WHERE project_id = {project_id:String} AND id = {id:String}
		 ORDER BY occurred_at DESC LIMIT 1`,
		clickhouse.Named("project_id", projectID), clickhouse.Named("id", id))
	if queryErr != nil {
		err = fmt.Errorf("auditchrepo: get event: %w", queryErr)
		return Event{}, err
	}
	defer rows.Close()

	if !rows.Next() {
		if rowsErr := rows.Err(); rowsErr != nil {
			err = fmt.Errorf("auditchrepo: get event: %w", rowsErr)
			return Event{}, err
		}
		// ErrNotFound is a legitimate outcome, not a failed call - the span
		// is not marked as an error for it.
		return Event{}, ErrNotFound
	}
	e, scanErr := scanEvent(rows)
	err = scanErr
	return e, err
}

// buildListQuery assembles the keyset query. Every value travels as a
// server-side query parameter, never as SQL text. Time parameters use
// DateNamed with millisecond scale: a positional time.Time would be sent at
// second precision and break the cursor's sub-second ordering.
//
// String filters go in base64-encoded and are decoded server-side with
// base64Decode(), rather than binding the raw value as {name:String}. None of
// these columns are charset-restricted on write, and ClickHouse's server-side
// parameter parser runs every String parameter through its escape-sequence
// reader regardless of type: a value containing a literal backslash either
// mismatches silently (a recognized escape like \a or \r is substituted with
// its control character before comparison) or the query fails outright
// (CANNOT_PARSE_ESCAPE_SEQUENCE, e.g. a trailing unescaped backslash). A
// base64 alphabet never contains a backslash, so it can't trigger either.
func buildListQuery(f ListFilter, limit int) (string, []any) {
	conds := []string{"project_id = {project_id:String}"}
	args := []any{clickhouse.Named("project_id", f.ProjectID)}

	addString := func(column, value string) {
		if value == "" {
			return
		}
		conds = append(conds, fmt.Sprintf("%s = base64Decode({%s:String})", column, column))
		args = append(args, clickhouse.Named(column, base64.StdEncoding.EncodeToString([]byte(value))))
	}
	addTime := func(name, op string, value time.Time) {
		if value.IsZero() {
			return
		}
		conds = append(conds, fmt.Sprintf("occurred_at %s {%s:DateTime64(3)}", op, name))
		args = append(args, clickhouse.DateNamed(name, value, clickhouse.MilliSeconds))
	}

	addTime("from_time", ">=", f.From)
	addTime("to_time", "<=", f.To)
	addString("actor_id", f.ActorID)
	addString("actor_type", f.ActorType)
	addString("action", f.Action)
	addString("resource_type", f.ResourceType)
	addString("resource_id", f.ResourceID)
	addString("outcome", f.Outcome)
	if f.Cursor != nil {
		conds = append(conds, "(occurred_at, id) < ({cursor_time:DateTime64(3)}, {cursor_id:String})")
		args = append(args,
			clickhouse.DateNamed("cursor_time", f.Cursor.OccurredAt, clickhouse.MilliSeconds),
			clickhouse.Named("cursor_id", f.Cursor.ID))
	}

	// limit is written into the SQL text rather than bound as {limit:UInt32}:
	// the server rejected the bound form ("Cannot parse quoted string"). It is
	// safe because it is an int produced by clampPageSize, never caller text.
	query := `SELECT ` + selectColumns + ` FROM audit.audit_events
		WHERE ` + strings.Join(conds, " AND ") + `
		ORDER BY occurred_at DESC, id DESC
		LIMIT 1 BY id
		LIMIT ` + strconv.Itoa(limit)
	return query, args
}

func clampPageSize(n int) int {
	return apipage.Clamp(n, DefaultPageSize, MaxPageSize)
}

func scanEvent(rows driver.Rows) (Event, error) {
	var e Event
	if err := rows.Scan(&e.ID, &e.ProjectID, &e.OccurredAt, &e.RecordedAt, &e.ActorType, &e.ActorID,
		&e.Action, &e.ResourceType, &e.ResourceID, &e.Outcome, &e.RetentionClass, &e.SourceService,
		&e.TraceID, &e.RequestID, &e.Metadata); err != nil {
		return Event{}, fmt.Errorf("auditchrepo: scan event: %w", err)
	}
	return e, nil
}
