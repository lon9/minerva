package notificationrepo_test

// Benchmark for notification-service-design.md 5章 / todo Phase 2
// ("未読一覧クエリのレイテンシ"). Run explicitly (it starts a real Postgres
// container and is not part of `go test`):
//
//	go test ./db/notificationrepo/ -run '^$' -bench . -benchtime 20x
//
// It measures a single Postgres node in a container on the developer's
// machine, so the numbers are a floor and a relative comparison across table
// sizes, not a production capacity figure.

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/notification/dbtest"
	"github.com/lon9/minerva/db/notificationrepo"
)

const (
	benchTargetRecipient = "bench-target"
	benchOtherRecipient  = "bench-other"
	benchInsertBatch     = 5_000
)

// BenchmarkListUnread measures EventRepository.List's latency (UnreadOnly)
// as notification_events grows, with a scope mix modeled on design doc 4章
// (most traffic is PRINCIPAL/PROJECT/OPERATOR noise addressed to someone
// else; only a small share is actually unread by the benchmark's target
// recipient, directly for PRINCIPAL/GLOBAL and via notification_recipients
// for PROJECT/OPERATOR).
func BenchmarkListUnread(b *testing.B) {
	for _, totalEvents := range []int{1_000, 10_000, 50_000} {
		b.Run(fmt.Sprintf("events=%d", totalEvents), func(b *testing.B) {
			pool := dbtest.NewPostgres(b)
			seedBenchEvents(b, pool, totalEvents)
			events := notificationrepo.NewEventRepository(pool)
			ctx := context.Background()

			latencies := make([]time.Duration, 0, b.N)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				start := time.Now()
				if _, err := events.List(ctx, benchTargetRecipient, notificationrepo.ListOptions{UnreadOnly: true}); err != nil {
					b.Fatalf("list unread: %v", err)
				}
				latencies = append(latencies, time.Since(start))
			}
			b.StopTimer()

			slices.Sort(latencies)
			b.ReportMetric(float64(latencies[len(latencies)/2].Microseconds())/1000, "p50-ms")
			b.ReportMetric(float64(latencies[len(latencies)*99/100].Microseconds())/1000, "p99-ms")
		})
	}
}

// seedBenchEvents inserts totalEvents notification_events rows: 1% each of
// PRINCIPAL/PROJECT/OPERATOR/GLOBAL addressed (directly or via fan-out) to
// benchTargetRecipient, the remaining 96% split across
// PRINCIPAL/PROJECT/OPERATOR addressed to benchOtherRecipient only. Rows are
// inserted directly via SQL in batches, not through EventRepository.Create,
// purely to keep setup fast - it is not part of what the benchmark measures.
func seedBenchEvents(b *testing.B, pool *pgxpool.Pool, totalEvents int) {
	b.Helper()
	ctx := context.Background()
	occurredAt := time.Date(2026, 9, 23, 0, 0, 0, 0, time.UTC)

	minePerScope := max(totalEvents/100/4, 1)
	noiseTotal := totalEvents - minePerScope*4
	noisePerScope := noiseTotal / 3

	var ids, eventTypes, sourceServices, scopes, principalIDs []string
	var occurredAts []time.Time
	var fanoutIDs []string
	n := 0
	add := func(scope string, principalID *string, fanout bool) {
		id := fmt.Sprintf("bench-%s-%d", scope, n)
		n++
		ids = append(ids, id)
		eventTypes = append(eventTypes, "bench.event")
		sourceServices = append(sourceServices, "bench")
		scopes = append(scopes, scope)
		if principalID != nil {
			principalIDs = append(principalIDs, *principalID)
		} else {
			principalIDs = append(principalIDs, "")
		}
		occurredAts = append(occurredAts, occurredAt.Add(time.Duration(n)*time.Millisecond))
		if fanout {
			fanoutIDs = append(fanoutIDs, id)
		}
	}

	target := benchTargetRecipient
	for i := 0; i < minePerScope; i++ {
		add("PRINCIPAL", &target, false)
		add("PROJECT", nil, true)
		add("OPERATOR", nil, true)
		add("GLOBAL", nil, false)
	}
	other := benchOtherRecipient
	for range noisePerScope {
		add("PRINCIPAL", &other, false)
		add("PROJECT", nil, false)
		add("OPERATOR", nil, false)
	}

	insertEventsBatch(b, ctx, pool, ids, eventTypes, sourceServices, scopes, principalIDs, occurredAts)
	insertRecipientsBatch(b, ctx, pool, fanoutIDs, target)
}

func insertEventsBatch(b *testing.B, ctx context.Context, pool *pgxpool.Pool, ids, eventTypes, sourceServices, scopes, principalIDs []string, occurredAts []time.Time) {
	b.Helper()
	for start := 0; start < len(ids); start += benchInsertBatch {
		end := min(start+benchInsertBatch, len(ids))
		_, err := pool.Exec(ctx,
			`INSERT INTO notification_events (id, event_type, source_service, scope, principal_id, occurred_at, payload)
			 SELECT unnest($1::text[]), unnest($2::text[]), unnest($3::text[]), unnest($4::text[]),
			        nullif(unnest($5::text[]), ''), unnest($6::timestamptz[]), '{}'`,
			ids[start:end], eventTypes[start:end], sourceServices[start:end], scopes[start:end],
			principalIDs[start:end], occurredAts[start:end],
		)
		if err != nil {
			b.Fatalf("seed events batch: %v", err)
		}
	}
}

func insertRecipientsBatch(b *testing.B, ctx context.Context, pool *pgxpool.Pool, eventIDs []string, recipientID string) {
	b.Helper()
	for start := 0; start < len(eventIDs); start += benchInsertBatch {
		end := min(start+benchInsertBatch, len(eventIDs))
		_, err := pool.Exec(ctx,
			`INSERT INTO notification_recipients (notification_event_id, recipient_id)
			 SELECT unnest($1::text[]), $2`,
			eventIDs[start:end], recipientID,
		)
		if err != nil {
			b.Fatalf("seed recipients batch: %v", err)
		}
	}
}
