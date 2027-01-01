package ai

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/db/airepo"
	"github.com/lon9/minerva/pkg/llm"
	"github.com/lon9/minerva/services/ai/agent"
)

// fakeUsageStore keeps one running total per credential.
type fakeUsageStore struct {
	total  int64
	adds   []airepo.UsageDelta
	keys   []airepo.UsageKey
	addErr error
	getErr error
}

func (s *fakeUsageStore) Add(_ context.Context, key airepo.UsageKey, _ time.Time, d airepo.UsageDelta) error {
	if s.addErr != nil {
		return s.addErr
	}
	s.keys = append(s.keys, key)
	s.adds = append(s.adds, d)
	s.total += d.InputTokens + d.OutputTokens
	return nil
}

func (s *fakeUsageStore) DayTokens(context.Context, string, time.Time) (int64, error) {
	return s.total, s.getErr
}

var testUsageKey = airepo.UsageKey{CredentialID: "cred-1", ProjectID: "proj-1", Feature: "analyze_failure"}

func TestUsageMeter_CheckReportsLevelFromTheDaysTotal(t *testing.T) {
	limits := DailyLimits{SoftTokens: 100, HardTokens: 200}
	tests := []struct {
		name  string
		total int64
		want  agent.QuotaLevel
	}{
		{"below soft", 99, agent.QuotaOK},
		{"exactly soft", 100, agent.QuotaSoft},
		{"between", 199, agent.QuotaSoft},
		{"exactly hard", 200, agent.QuotaHard},
		{"above hard", 500, agent.QuotaHard},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			m := NewUsageMeter(&fakeUsageStore{total: tc.total}, testUsageKey, limits, nil)

			// Act
			got, err := m.Check(context.Background())

			// Assert
			if err != nil || got != tc.want {
				t.Fatalf("Check = (%v, %v), want %v", got, err, tc.want)
			}
		})
	}
}

func TestUsageMeter_ZeroLimitsDisableEachLevel(t *testing.T) {
	// Arrange
	m := NewUsageMeter(&fakeUsageStore{total: 1 << 40}, testUsageKey, DailyLimits{}, nil)

	// Act
	got, err := m.Check(context.Background())

	// Assert
	if err != nil || got != agent.QuotaOK {
		t.Fatalf("Check = (%v, %v), want OK with no limits", got, err)
	}
}

func TestUsageMeter_RecordStoresTheCallUnderItsKeyAndReturnsTheNewLevel(t *testing.T) {
	// Arrange
	store := &fakeUsageStore{total: 90}
	m := NewUsageMeter(store, testUsageKey, DailyLimits{SoftTokens: 100, HardTokens: 200}, nil)

	// Act
	got, err := m.Record(context.Background(), llm.Usage{InputTokens: 8, OutputTokens: 4})

	// Assert
	if err != nil || got != agent.QuotaSoft {
		t.Fatalf("Record = (%v, %v), want soft", got, err)
	}
	if len(store.adds) != 1 || store.keys[0] != testUsageKey ||
		store.adds[0] != (airepo.UsageDelta{InputTokens: 8, OutputTokens: 4, Requests: 1}) {
		t.Fatalf("stored %+v under %+v", store.adds, store.keys)
	}
}

func TestUsageMeter_NotifiesOnlyWhenTheSoftLimitIsCrossed(t *testing.T) {
	// Arrange
	var notified []int64
	store := &fakeUsageStore{total: 80}
	m := NewUsageMeter(store, testUsageKey, DailyLimits{SoftTokens: 100}, nil)
	m.OnSoftLimit = func(_ context.Context, _ airepo.UsageKey, total int64) { notified = append(notified, total) }
	ctx := context.Background()

	// Act: 80 -> 90 (below), 90 -> 110 (crosses), 110 -> 130 (already over)
	for _, tokens := range []int{10, 20, 20} {
		if _, err := m.Record(ctx, llm.Usage{InputTokens: tokens}); err != nil {
			t.Fatalf("Record: %v", err)
		}
	}

	// Assert
	if len(notified) != 1 || notified[0] != 110 {
		t.Fatalf("notified = %v, want exactly one call at 110", notified)
	}
}

func TestUsageMeter_FailsClosedOnStoreErrors(t *testing.T) {
	boom := errors.New("db down")
	tests := []struct {
		name  string
		store *fakeUsageStore
		call  func(*UsageMeter) error
	}{
		{"check read", &fakeUsageStore{getErr: boom}, func(m *UsageMeter) error { _, err := m.Check(context.Background()); return err }},
		{"record write", &fakeUsageStore{addErr: boom}, func(m *UsageMeter) error {
			_, err := m.Record(context.Background(), llm.Usage{InputTokens: 1})
			return err
		}},
		{"record read", &fakeUsageStore{getErr: boom}, func(m *UsageMeter) error {
			_, err := m.Record(context.Background(), llm.Usage{InputTokens: 1})
			return err
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := NewUsageMeter(tc.store, testUsageKey, DailyLimits{HardTokens: 10}, nil)
			if err := tc.call(m); !errors.Is(err, boom) {
				t.Fatalf("err = %v, want wrapped store error", err)
			}
		})
	}
}

func TestUsageMeter_StopsALoopOnceTheHardLimitIsCrossed(t *testing.T) {
	// Arrange: the day already used 95 of 100 tokens, one model call spends 10.
	store := &fakeUsageStore{total: 95}
	m := NewUsageMeter(store, testUsageKey, DailyLimits{HardTokens: 100}, nil)

	// Act
	level, err := m.Record(context.Background(), llm.Usage{InputTokens: 6, OutputTokens: 4})

	// Assert
	if err != nil || level != agent.QuotaHard {
		t.Fatalf("Record = (%v, %v), want hard", level, err)
	}
}
