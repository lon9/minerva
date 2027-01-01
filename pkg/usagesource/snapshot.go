package usagesource

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/lon9/minerva/pkg/connecterr"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/pagetoken"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
)

const (
	defaultSnapshotPageSize = 1000
	maxSnapshotPageSize     = 5000
)

// LatestFunc returns the latest per-Project measurement and when it was taken.
// A zero time means nothing has been measured yet.
type LatestFunc func(ctx context.Context) (valuesByProject map[string]int64, measuredAt time.Time, err error)

// snapshotBackend serves one snapshot meter from a source's latest measurement.
type snapshotBackend struct {
	meter, unit string
	latest      LatestFunc
}

// NewSnapshotBackend returns a Backend that declares a single snapshot meter
// and serves it from latest, which must be cheap: the source keeps its last
// scan and the RPC returns that, rather than measuring on every call. Values
// are returned ordered by project id and paged with an opaque token.
func NewSnapshotBackend(meter, unit string, latest LatestFunc) Backend {
	return &snapshotBackend{meter: meter, unit: unit, latest: latest}
}

func (s *snapshotBackend) SupportedMeters() []*meteringv1.SupportedMeter {
	return []*meteringv1.SupportedMeter{{Meter: s.meter, Kind: meteringv1.MeterKind_METER_KIND_SNAPSHOT}}
}

func (s *snapshotBackend) Snapshot(ctx context.Context, _ []string, pageSize int, pageToken string) (*meteringv1.GetSnapshotResponse, error) {
	usage, measuredAt, err := s.latest(ctx)
	if err != nil {
		return nil, connecterr.Cause(connect.CodeUnavailable, fmt.Errorf("usage is not available: %w", err))
	}
	return SnapshotPage(s.meter, s.unit, usage, measuredAt, pageSize, pageToken)
}

// SnapshotPage returns one page of usage ordered by project id. A zero
// measuredAt means nothing was measured yet, which is UNAVAILABLE rather than
// an empty answer: an empty answer would read as "every Project uses nothing".
func SnapshotPage(meter, unit string, usage map[string]int64, measuredAt time.Time, pageSize int, pageToken string) (*meteringv1.GetSnapshotResponse, error) {
	after, err := pagetoken.DecodeName(pageToken)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "invalid page_token")
	}
	if measuredAt.IsZero() {
		return nil, connect.NewError(connect.CodeUnavailable, "usage has not been measured yet")
	}
	projects := make([]string, 0, len(usage))
	for id := range usage {
		if id > after {
			projects = append(projects, id)
		}
	}
	sort.Strings(projects)
	resp := &meteringv1.GetSnapshotResponse{MeasureTime: timestamppb.New(measuredAt)}
	if limit := apipage.Clamp(pageSize, defaultSnapshotPageSize, maxSnapshotPageSize); len(projects) > limit {
		projects = projects[:limit]
		resp.NextPageToken = pagetoken.EncodeName(projects[limit-1])
	}
	for _, id := range projects {
		resp.Values = append(resp.Values, &meteringv1.SnapshotValue{
			ProjectId: id, Meter: meter, Value: float64(usage[id]), Unit: unit,
		})
	}
	return resp, nil
}

func (s *snapshotBackend) Interval(context.Context, []string, time.Time, time.Time, int, string) (*meteringv1.GetIntervalUsageResponse, error) {
	return nil, errors.New("usagesource: no interval meters")
}
