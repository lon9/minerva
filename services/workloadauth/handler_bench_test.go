package workloadauth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// These measure the handler's own cost (routing, permission cache, header
// handling) with a fake verifier and checker. Real JWT verification and the
// IAM Authz round trip are not included: the first is pkg/tokenverify's cost,
// the second is the cache-miss latency every ForwardAuth request would pay
// without the cache.

func benchRequest() *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/application/projects/p1", nil)
	req.Header.Set("Authorization", "Bearer user-token")
	return req
}

func BenchmarkHandler_cacheHit(b *testing.B) {
	h := newHandler(&fakeChecker{allowed: true}, time.Now)
	h.ServeHTTP(httptest.NewRecorder(), benchRequest()) // warm the cache
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		req := benchRequest()
		for pb.Next() {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				b.Fatalf("code = %d", rec.Code)
			}
		}
	})
}

func BenchmarkHandler_cacheMiss(b *testing.B) {
	c := &fakeChecker{allowed: true}
	now := time.Unix(0, 0)
	h := newHandler(c, func() time.Time { now = now.Add(2 * AllowTTL); return now })
	req := benchRequest()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("code = %d", rec.Code)
		}
	}
}
