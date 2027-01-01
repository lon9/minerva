package auditchrepo_test

// Benchmarks for audit-log-design.md 7章 / todo Phase 2. Run explicitly (they
// start real ClickHouse containers and are not part of `go test`):
//
//	go test ./db/auditchrepo/ -run '^$' -bench . -benchtime 20x
//
// They measure a single ClickHouse node in a container on the developer's
// machine, so the numbers are a floor and a relative comparison between query
// shapes, not a production capacity figure.

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/lon9/minerva/db/auditchrepo"
)

const (
	benchRows       = 200_000
	benchLoadBatch  = 10_000
	benchDupEvery   = 100 // every 100th event is stored twice, like a resend under another token
	benchPageSize   = 50
	benchProjectKey = "proj-bench"
)

func BenchmarkBatchInsert(b *testing.B) {
	for _, size := range []int{100, 1_000, 10_000, 50_000} {
		b.Run(fmt.Sprintf("batch=%d", size), func(b *testing.B) {
			f := newFixture(b)
			ctx := context.Background()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				events := benchEvents(benchProjectKey, i*size, size)
				b.StartTimer()
				if err := f.repo.BatchInsert(ctx, events, fmt.Sprintf("bench-%d-%d", size, i)); err != nil {
					b.Fatalf("batch insert: %v", err)
				}
			}
			b.ReportMetric(float64(size)*float64(b.N)/b.Elapsed().Seconds(), "events/s")
		})
	}
}

// BenchmarkList compares the read shapes of audit-log-design.md 4.1節 on a
// table holding benchRows events (1% physical duplicates): the repository's
// LIMIT 1 BY id against FINAL, for the first page and for a filter on a
// column outside the sort key.
func BenchmarkList(b *testing.B) {
	f := newFixture(b)
	ctx := context.Background()
	loadBenchRows(b, f)

	cases := []struct {
		name string
		run  func() error
	}{
		{"first page/LIMIT 1 BY id", func() error {
			_, err := f.repo.List(ctx, auditchrepo.ListFilter{ProjectID: benchProjectKey, PageSize: benchPageSize})
			return err
		}},
		{"first page/FINAL", func() error {
			return drain(f, `SELECT id FROM audit.audit_events FINAL WHERE project_id = 'proj-bench'
				ORDER BY occurred_at DESC, id DESC LIMIT 50`)
		}},
		{"actor filter/LIMIT 1 BY id", func() error {
			_, err := f.repo.List(ctx, auditchrepo.ListFilter{ProjectID: benchProjectKey, ActorID: "user-7", PageSize: benchPageSize})
			return err
		}},
		{"actor filter/FINAL", func() error {
			return drain(f, `SELECT id FROM audit.audit_events FINAL WHERE project_id = 'proj-bench' AND actor_id = 'user-7'
				ORDER BY occurred_at DESC, id DESC LIMIT 50`)
		}},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			latencies := make([]time.Duration, 0, b.N)
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				start := time.Now()
				if err := tc.run(); err != nil {
					b.Fatalf("query: %v", err)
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

func drain(f *fixture, query string) error {
	rows, err := f.runtime.Query(context.Background(), query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
	}
	return rows.Err()
}

// loadBenchRows stores benchRows events spread over two months (two
// partitions), about a percent of them a second time under another token.
func loadBenchRows(b *testing.B, f *fixture) {
	b.Helper()
	for offset := 0; offset < benchRows; offset += benchLoadBatch {
		events := benchEvents(benchProjectKey, offset, benchLoadBatch)
		insert(b, f, fmt.Sprintf("load-%d", offset), events...)
		var dups []auditchrepo.Event
		for i, e := range events {
			if (offset+i)%benchDupEvery == 0 {
				dups = append(dups, e)
			}
		}
		insert(b, f, fmt.Sprintf("load-dup-%d", offset), dups...)
	}
}

// benchEvents builds count events numbered from start, one per second over
// two months, with a small set of actors.
func benchEvents(projectID string, start, count int) []auditchrepo.Event {
	events := make([]auditchrepo.Event, count)
	for i := range events {
		n := start + i
		e := newEvent(projectID, n, baseTime.Add(time.Duration(n%(60*24*3600))*time.Second))
		e.ActorID = fmt.Sprintf("user-%d", n%50)
		events[i] = e
	}
	return events
}
