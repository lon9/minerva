package ai

import (
	"context"
	"fmt"
	"time"

	"github.com/lon9/minerva/db/airepo"
	"github.com/lon9/minerva/pkg/llm"
	"github.com/lon9/minerva/services/ai/agent"
)

// UsageStore is the slice of airepo.UsageRepository the meter needs.
type UsageStore interface {
	Add(ctx context.Context, key airepo.UsageKey, at time.Time, delta airepo.UsageDelta) error
	DayTokens(ctx context.Context, credentialID string, at time.Time) (int64, error)
}

// DailyLimits are per-credential, per-UTC-day token limits (input+output). A
// zero value disables that level. The day's total is summed over every project
// and feature using the credential, since the key holder pays for all of it.
type DailyLimits struct {
	SoftTokens int64
	HardTokens int64
}

func (l DailyLimits) level(total int64) agent.QuotaLevel {
	switch {
	case l.HardTokens > 0 && total >= l.HardTokens:
		return agent.QuotaHard
	case l.SoftTokens > 0 && total >= l.SoftTokens:
		return agent.QuotaSoft
	}
	return agent.QuotaOK
}

// UsageMeter implements agent.Quota on top of ai_usage_daily for one run: Record
// writes each model call under the run's credential, project and feature.
type UsageMeter struct {
	store  UsageStore
	key    airepo.UsageKey
	limits DailyLimits
	now    func() time.Time
	// OnSoftLimit, when set, is called when a Record moves the day's total from
	// below the soft limit to at or above it, so it fires once per credential-day
	// (up to concurrent runs racing on the boundary). It is best-effort and must
	// not block.
	OnSoftLimit func(ctx context.Context, key airepo.UsageKey, total int64)
}

var (
	_ agent.Quota = (*UsageMeter)(nil)
	_ UsageStore  = (*airepo.UsageRepository)(nil)
)

// NewUsageMeter returns a meter for one run. A nil now uses time.Now.
func NewUsageMeter(store UsageStore, key airepo.UsageKey, limits DailyLimits, now func() time.Time) *UsageMeter {
	if now == nil {
		now = time.Now
	}
	return &UsageMeter{store: store, key: key, limits: limits, now: now}
}

// Check reports the level of the credential's day before a run starts.
func (m *UsageMeter) Check(ctx context.Context) (agent.QuotaLevel, error) {
	total, err := m.store.DayTokens(ctx, m.key.CredentialID, m.now())
	if err != nil {
		return agent.QuotaOK, fmt.Errorf("ai: read daily usage: %w", err)
	}
	return m.limits.level(total), nil
}

// Record adds one model call to the day and reports the new level.
func (m *UsageMeter) Record(ctx context.Context, usage llm.Usage) (agent.QuotaLevel, error) {
	now := m.now()
	delta := airepo.UsageDelta{InputTokens: int64(usage.InputTokens), OutputTokens: int64(usage.OutputTokens), Requests: 1}
	if err := m.store.Add(ctx, m.key, now, delta); err != nil {
		return agent.QuotaOK, fmt.Errorf("ai: record usage: %w", err)
	}
	total, err := m.store.DayTokens(ctx, m.key.CredentialID, now)
	if err != nil {
		return agent.QuotaOK, fmt.Errorf("ai: read daily usage: %w", err)
	}
	soft := m.limits.SoftTokens
	if m.OnSoftLimit != nil && soft > 0 && total >= soft && total-delta.InputTokens-delta.OutputTokens < soft {
		m.OnSoftLimit(ctx, m.key, total)
	}
	return m.limits.level(total), nil
}
