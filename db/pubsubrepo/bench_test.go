package pubsubrepo_test

// Benchmark for the convergence loop's work-queue query (pubsub-service-design.md
// 4). Run explicitly (it starts a real Postgres container and is not part of
// `go test`):
//
//	go test ./db/pubsubrepo/ -run '^$' -bench LeaseDue -benchtime 200x
//
// A single Postgres node in a container on the developer's machine: a floor and
// a relative comparison across table sizes, not a production capacity figure.

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/lon9/minerva/db/pubsub/dbtest"
	"github.com/lon9/minerva/db/pubsubrepo"
)

// BenchmarkLeaseDue measures Topics.LeaseDue as pubsub_topics grows. "idle" is
// the poll that finds nothing due (every replica runs it for each kind every
// couple of seconds); "due" finds a full batch.
func BenchmarkLeaseDue(b *testing.B) {
	const batch = 20
	for _, rows := range []int{10_000, 100_000, 500_000} {
		pool := dbtest.NewPostgres(b)
		ctx := context.Background()
		// All rows ACTIVE and not due until an hour from now, as in steady state.
		_, err := pool.Exec(ctx, `
			INSERT INTO pubsub_topics (project_id, name, retention_seconds, max_bytes, max_msg_bytes, state, next_attempt_at)
			SELECT gen_random_uuid(), 't' || g, 60, 1024, 1024, 'ACTIVE', now() + interval '1 hour' + g * interval '1 millisecond'
			FROM generate_series(1, $1) g`, rows)
		if err != nil {
			b.Fatalf("seed: %v", err)
		}
		if _, err := pool.Exec(ctx, `ANALYZE pubsub_topics`); err != nil {
			b.Fatalf("analyze: %v", err)
		}
		topics := pubsubrepo.NewTopicRepository(pool)

		b.Run(fmt.Sprintf("idle/rows=%d", rows), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				got, err := topics.LeaseDue(ctx, batch, 2*time.Minute)
				if err != nil || len(got) != 0 {
					b.Fatalf("lease: %d rows, err %v", len(got), err)
				}
			}
		})
		b.Run(fmt.Sprintf("due/rows=%d", rows), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				_, err := pool.Exec(ctx, `
					UPDATE pubsub_topics SET next_attempt_at = now()
					WHERE id IN (SELECT id FROM pubsub_topics ORDER BY next_attempt_at DESC LIMIT $1)`, batch)
				if err != nil {
					b.Fatalf("make due: %v", err)
				}
				b.StartTimer()
				got, err := topics.LeaseDue(ctx, batch, 2*time.Minute)
				if err != nil || len(got) != batch {
					b.Fatalf("lease: %d rows, err %v", len(got), err)
				}
			}
		})
	}
}
