package auditchrepo_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/lon9/minerva/db/auditchrepo"
)

// fakeConn is a minimal ClickHouse conn that fails immediately, so these
// tests can prove span instrumentation without a real ClickHouse container
// (this package's other tests use chdbtest for behavioral coverage).
type fakeConn struct {
	prepareBatchErr error
	queryErr        error
}

func (f fakeConn) PrepareBatch(context.Context, string, ...driver.PrepareBatchOption) (driver.Batch, error) {
	return nil, f.prepareBatchErr
}

func (f fakeConn) Query(context.Context, string, ...any) (driver.Rows, error) {
	return nil, f.queryErr
}

// installInMemoryTracerProvider swaps the process-global TracerProvider for
// one backed by an in-memory exporter, restoring the previous provider on
// cleanup, mirroring pkg/authz's identical test helper.
func installInMemoryTracerProvider(t *testing.T) *tracetest.InMemoryExporter {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSyncer(exporter),
		sdktrace.WithResource(resource.NewSchemaless()),
	)
	prevTP := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() {
		_ = tp.Shutdown(context.Background())
		otel.SetTracerProvider(prevTP)
	})
	return exporter
}

func clientSpans(exporter *tracetest.InMemoryExporter) []tracetest.SpanStub {
	var spans []tracetest.SpanStub
	for _, span := range exporter.GetSpans() {
		if span.SpanKind == trace.SpanKindClient {
			spans = append(spans, span)
		}
	}
	return spans
}

// TestEventRepository_BatchInsert_RecordsClientSpan proves BatchInsert wraps
// its ClickHouse write in an OTel client span: the writer's core data path
// (audit-log-design.md 4.1節) was otherwise the only untraced hop in the
// whole ingest RPC, because ClickHouse has no auto-instrumentation the way
// pgx/gRPC/Connect do (pkg/observability's design doc). The error path is
// exercised (not a real ClickHouse round trip) because fakeConn is enough to
// prove the span exists and is marked failed; happy-path behavior is already
// covered by this package's real-ClickHouse tests.
func TestEventRepository_BatchInsert_RecordsClientSpan(t *testing.T) {
	// Arrange
	exporter := installInMemoryTracerProvider(t)
	wantErr := errors.New("boom")
	repo := auditchrepo.NewEventRepository(fakeConn{prepareBatchErr: wantErr})
	event := newEvent(project(t), 1, baseTime)

	// Act
	err := repo.BatchInsert(context.Background(), []auditchrepo.Event{event}, "tok-1")

	// Assert
	if err == nil {
		t.Fatal("BatchInsert: expected an error from the fake connection, got nil")
	}
	spans := clientSpans(exporter)
	if len(spans) == 0 {
		t.Fatal("expected at least one client span recorded for BatchInsert, got none")
	}
	if got := spans[0].Status.Code; got != codes.Error {
		t.Fatalf("span status = %v, want codes.Error", got)
	}
}

// TestEventRepository_List_RecordsClientSpan mirrors
// TestEventRepository_BatchInsert_RecordsClientSpan for List's read path.
func TestEventRepository_List_RecordsClientSpan(t *testing.T) {
	// Arrange
	exporter := installInMemoryTracerProvider(t)
	wantErr := errors.New("boom")
	repo := auditchrepo.NewEventRepository(fakeConn{queryErr: wantErr})

	// Act
	_, err := repo.List(context.Background(), auditchrepo.ListFilter{ProjectID: project(t)})

	// Assert
	if err == nil {
		t.Fatal("List: expected an error from the fake connection, got nil")
	}
	spans := clientSpans(exporter)
	if len(spans) == 0 {
		t.Fatal("expected at least one client span recorded for List, got none")
	}
	if got := spans[0].Status.Code; got != codes.Error {
		t.Fatalf("span status = %v, want codes.Error", got)
	}
}

// TestEventRepository_Get_RecordsClientSpan mirrors
// TestEventRepository_BatchInsert_RecordsClientSpan for Get's read path.
func TestEventRepository_Get_RecordsClientSpan(t *testing.T) {
	// Arrange
	exporter := installInMemoryTracerProvider(t)
	wantErr := errors.New("boom")
	repo := auditchrepo.NewEventRepository(fakeConn{queryErr: wantErr})

	// Act
	_, err := repo.Get(context.Background(), project(t), eventID(1))

	// Assert
	if err == nil {
		t.Fatal("Get: expected an error from the fake connection, got nil")
	}
	spans := clientSpans(exporter)
	if len(spans) == 0 {
		t.Fatal("expected at least one client span recorded for Get, got none")
	}
	if got := spans[0].Status.Code; got != codes.Error {
		t.Fatalf("span status = %v, want codes.Error", got)
	}
}
