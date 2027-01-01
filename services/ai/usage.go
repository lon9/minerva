package ai

import (
	"context"
	"sort"
	"time"
	"uuid"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/airepo"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
)

const (
	defaultUsageDays = 30
	maxUsageDays     = 90
)

// UsageReader is the slice of airepo.UsageRepository GetAiUsage needs.
type UsageReader interface {
	ListByProject(ctx context.Context, projectID string, from, to time.Time) ([]airepo.DailyUsage, error)
}

// WithUsageReader enables GetAiUsage. A nil now uses time.Now. Without it the
// RPC is Unimplemented.
func WithUsageReader(r UsageReader, now func() time.Time) ConnectServerOption {
	if now == nil {
		now = time.Now
	}
	return func(s *ConnectServer) { s.usage, s.now = r, now }
}

// GetAiUsage returns the project's token usage per UTC day and feature over
// the last days days (today included). Rows recorded under different
// credentials are merged, so the response never exposes credential ids.
func (s *ConnectServer) GetAiUsage(ctx context.Context, req *aiv1.GetAiUsageRequest) (*aiv1.GetAiUsageResponse, error) {
	if s.usage == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "ai: usage is not configured")
	}
	projectID := req.GetProjectId()
	if err := s.requirePermission(ctx, projectID, PermissionUsageRead); err != nil {
		return nil, err
	}
	if _, err := uuid.Parse(projectID); err != nil {
		return nil, invalid("project_id must be a UUID")
	}
	days := int(req.GetDays())
	switch {
	case days < 0 || days > maxUsageDays:
		return nil, invalid("days must be between 0 and 90")
	case days == 0:
		days = defaultUsageDays
	}

	y, m, d := s.now().UTC().Date()
	to := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	from := to.AddDate(0, 0, -(days - 1))
	rows, err := s.usage.ListByProject(ctx, projectID, from, to)
	if err != nil {
		return nil, storeError(ctx, s.logger, "list usage", err)
	}
	return &aiv1.GetAiUsageResponse{Days: mergeUsage(rows)}, nil
}

type usageBucket struct {
	date    time.Time
	feature string
}

// mergeUsage sums rows that share a day and feature, ordered by day then feature.
func mergeUsage(rows []airepo.DailyUsage) []*aiv1.AiUsageDay {
	sums := make(map[usageBucket]*aiv1.AiUsageDay, len(rows))
	for _, r := range rows {
		k := usageBucket{r.Date, r.Feature}
		day, ok := sums[k]
		if !ok {
			day = &aiv1.AiUsageDay{DayStartTime: timestamppb.New(r.Date), Feature: r.Feature}
			sums[k] = day
		}
		day.InputTokens += r.InputTokens
		day.OutputTokens += r.OutputTokens
		day.Requests += r.Requests
	}
	out := make([]*aiv1.AiUsageDay, 0, len(sums))
	for _, d := range sums {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if !a.DayStartTime.AsTime().Equal(b.DayStartTime.AsTime()) {
			return a.DayStartTime.AsTime().Before(b.DayStartTime.AsTime())
		}
		return a.Feature < b.Feature
	})
	return out
}
