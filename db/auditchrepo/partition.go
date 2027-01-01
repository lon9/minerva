package auditchrepo

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
)

// ErrInvalidPartition is returned for a partition that is not a plain
// retention class and a yyyymm month. DropPartition splices it into SQL text
// (ClickHouse takes a partition as an expression, not a parameter), so it is
// validated rather than escaped.
var ErrInvalidPartition = errors.New("auditchrepo: invalid partition")

var (
	retentionClassPattern = regexp.MustCompile(`^[a-z0-9]{1,16}$`)
	// partitionExprPattern matches system.parts.partition for this table's key,
	// ('90d',202609).
	partitionExprPattern = regexp.MustCompile(`^\('([a-z0-9]{1,16})',(\d{6})\)$`)
)

// Partition identifies one audit_events partition: its retention class and the
// month of occurred_at it holds (audit-log-design.md 4.1節).
type Partition struct {
	RetentionClass string
	Month          int // yyyymm
}

func (p Partition) validate() error {
	if !retentionClassPattern.MatchString(p.RetentionClass) {
		return fmt.Errorf("%w: retention class %q", ErrInvalidPartition, p.RetentionClass)
	}
	month := p.Month % 100
	if p.Month < 100000 || p.Month > 999999 || month < 1 || month > 12 {
		return fmt.Errorf("%w: month %d is not yyyymm", ErrInvalidPartition, p.Month)
	}
	return nil
}

// ProjectExtent is how recent one project's data in a partition is: the
// largest recorded_at, the axis the archive watermark is on (4.3節).
type ProjectExtent struct {
	ProjectID     string
	MaxRecordedAt time.Time
}

// partitionReader is the read-only half: the runtime user, which can SELECT
// events.
type partitionReader interface {
	Query(ctx context.Context, query string, args ...any) (driver.Rows, error)
}

// partitionPruner is the pruning user's half: ALTER DELETE on the events table
// and SELECT on system.parts, so it can list and drop partitions but cannot read
// a row.
type partitionPruner interface {
	Query(ctx context.Context, query string, args ...any) (driver.Rows, error)
	Exec(ctx context.Context, query string, args ...any) error
}

// PartitionRepository is the pruning job's access to audit_events. It is kept
// apart from EventRepository, which has no Exec and exposes no destructive
// method (4.4節); the two connections it takes are different users on purpose.
type PartitionRepository struct {
	read  partitionReader
	prune partitionPruner
}

// NewPartitionRepository takes the runtime user's connection to read events
// with and the pruning user's connection to list and drop partitions with. They
// must not be swapped: the pruning user cannot read events, and the runtime user
// can neither drop nor see the table's parts.
func NewPartitionRepository(read partitionReader, prune partitionPruner) *PartitionRepository {
	return &PartitionRepository{read: read, prune: prune}
}

// Partitions lists the table's active partitions, once each, as the pruning
// user (the runtime user has no access to system.parts).
func (r *PartitionRepository) Partitions(ctx context.Context) ([]Partition, error) {
	ctx, span := otel.Tracer(otelTracerName).Start(ctx, "auditchrepo.PartitionRepository.Partitions", trace.WithSpanKind(trace.SpanKindClient))
	var err error
	defer func() { endSpan(span, err) }()

	rows, queryErr := r.prune.Query(ctx,
		`SELECT DISTINCT partition FROM system.parts
		 WHERE database = 'audit' AND table = 'audit_events' AND active
		 ORDER BY partition`)
	if queryErr != nil {
		err = fmt.Errorf("auditchrepo: list partitions: %w", queryErr)
		return nil, err
	}
	defer rows.Close()

	var out []Partition
	for rows.Next() {
		var expr string
		if scanErr := rows.Scan(&expr); scanErr != nil {
			err = fmt.Errorf("auditchrepo: scan partition: %w", scanErr)
			return nil, err
		}
		m := partitionExprPattern.FindStringSubmatch(expr)
		if m == nil {
			err = fmt.Errorf("auditchrepo: unexpected partition expression %q", expr)
			return nil, err
		}
		month, _ := strconv.Atoi(m[2])
		out = append(out, Partition{RetentionClass: m[1], Month: month})
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		err = fmt.Errorf("auditchrepo: list partitions: %w", rowsErr)
		return nil, err
	}
	return out, nil
}

// ProjectExtents returns, for each project that has rows in p, its newest
// recorded_at. The partition filter lets ClickHouse read only that partition.
func (r *PartitionRepository) ProjectExtents(ctx context.Context, p Partition) ([]ProjectExtent, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	ctx, span := otel.Tracer(otelTracerName).Start(ctx, "auditchrepo.PartitionRepository.ProjectExtents", trace.WithSpanKind(trace.SpanKindClient))
	var err error
	defer func() { endSpan(span, err) }()

	rows, queryErr := r.read.Query(ctx,
		`SELECT project_id, max(recorded_at) FROM audit.audit_events
		 WHERE retention_class = {class:String} AND toYYYYMM(occurred_at) = {month:UInt32}
		 GROUP BY project_id ORDER BY project_id`,
		clickhouse.Named("class", p.RetentionClass), clickhouse.Named("month", strconv.Itoa(p.Month)))
	if queryErr != nil {
		err = fmt.Errorf("auditchrepo: partition extents: %w", queryErr)
		return nil, err
	}
	defer rows.Close()

	var out []ProjectExtent
	for rows.Next() {
		var e ProjectExtent
		if scanErr := rows.Scan(&e.ProjectID, &e.MaxRecordedAt); scanErr != nil {
			err = fmt.Errorf("auditchrepo: scan partition extent: %w", scanErr)
			return nil, err
		}
		out = append(out, e)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		err = fmt.Errorf("auditchrepo: partition extents: %w", rowsErr)
		return nil, err
	}
	return out, nil
}

// DropPartition removes p and everything in it. It is the only destructive
// operation in this package, and the caller decides when it is safe.
func (r *PartitionRepository) DropPartition(ctx context.Context, p Partition) error {
	if err := p.validate(); err != nil {
		return err
	}
	ctx, span := otel.Tracer(otelTracerName).Start(ctx, "auditchrepo.PartitionRepository.DropPartition", trace.WithSpanKind(trace.SpanKindClient))
	var err error
	defer func() { endSpan(span, err) }()

	// The partition expression cannot be a query parameter; validate() has
	// reduced both parts to [a-z0-9] and six digits.
	stmt := fmt.Sprintf(`ALTER TABLE audit.audit_events DROP PARTITION ('%s', %d)`, p.RetentionClass, p.Month)
	if execErr := r.prune.Exec(ctx, stmt); execErr != nil {
		err = fmt.Errorf("auditchrepo: drop partition (%s, %d): %w", p.RetentionClass, p.Month, execErr)
		return err
	}
	return nil
}
