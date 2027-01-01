package workloadobs

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// defaultRetention is what Prometheus keeps when neither retention flag is set.
const defaultRetention = 15 * 24 * time.Hour

// maxFlagsBodyBytes caps a /api/v1/status/flags response (a few KiB in practice).
const maxFlagsBodyBytes = 1 << 20

type promFlagsResponse struct {
	Status string            `json:"status"`
	Data   map[string]string `json:"data"`
}

// RetentionSeconds reports how long the cluster's Prometheus keeps data, from
// its storage.tsdb.retention.time flag (ADR-0123 Phase 0 M6). With neither
// retention flag set the Prometheus default of 15d applies. ok is false when
// only retention.size is set: the age of the oldest sample is then not bounded
// by time, so there is no period to report.
func (p *Prometheus) RetentionSeconds(ctx context.Context, clusterID string) (seconds int64, ok bool, err error) {
	resp, err := proxyGet(ctx, p.transport, clusterID, p.target, "/api/v1/status/flags", nil)
	if err != nil {
		return 0, false, err
	}
	defer resp.Body.Close()

	var body promFlagsResponse
	if err := json.NewDecoder(capBody(resp.Body, maxFlagsBodyBytes)).Decode(&body); err != nil {
		return 0, false, fmt.Errorf("%w: undecodable prometheus response", ErrBackendUnavailable)
	}
	if body.Status != "success" {
		return 0, false, fmt.Errorf("%w: prometheus flags query failed", ErrBackendUnavailable)
	}
	retention, err := parseRetention(body.Data["storage.tsdb.retention.time"])
	if err != nil {
		return 0, false, fmt.Errorf("%w: retention.time: %v", ErrBackendUnavailable, err)
	}
	if retention == 0 {
		if size := body.Data["storage.tsdb.retention.size"]; size != "" && size != "0B" && size != "0" {
			return 0, false, nil
		}
		retention = defaultRetention
	}
	return int64(retention / time.Second), true, nil
}

// promDurationUnits are the units of Prometheus's duration syntax, longest
// first so "ms" is not read as "m".
var promDurationUnits = []struct {
	suffix string
	unit   time.Duration
}{
	{"ms", time.Millisecond},
	{"y", 365 * 24 * time.Hour},
	{"w", 7 * 24 * time.Hour},
	{"d", 24 * time.Hour},
	{"h", time.Hour},
	{"m", time.Minute},
	{"s", time.Second},
}

// parseRetention parses a Prometheus duration such as "15d", "2h" or "1w2d".
// The empty string is zero (flag unset). Negative or malformed input is an
// error.
func parseRetention(s string) (time.Duration, error) {
	if s == "" {
		return 0, nil
	}
	var total time.Duration
	rest := s
	for rest != "" {
		digits := 0
		for digits < len(rest) && rest[digits] >= '0' && rest[digits] <= '9' {
			digits++
		}
		if digits == 0 {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
		n, err := strconv.ParseInt(rest[:digits], 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
		rest = rest[digits:]
		matched := false
		for _, u := range promDurationUnits {
			if strings.HasPrefix(rest, u.suffix) {
				total += time.Duration(n) * u.unit
				rest = rest[len(u.suffix):]
				matched = true
				break
			}
		}
		if !matched {
			return 0, fmt.Errorf("invalid duration %q", s)
		}
	}
	return total, nil
}
