package secret_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/secret"
)

type fakeMaintenance struct {
	deletable int
	cutoffs   []time.Time
	usage     map[string]int64
	err       error
}

func (f *fakeMaintenance) PurgeDeleted(_ context.Context, cutoff time.Time, limit int) (int, error) {
	f.cutoffs = append(f.cutoffs, cutoff)
	n := min(f.deletable, limit)
	f.deletable -= n
	return n, f.err
}

func (f *fakeMaintenance) KeyUsage(context.Context) (map[string]int64, error) { return f.usage, f.err }

func TestPurgeRemovesEverythingPastTheGraceInBatches(t *testing.T) {
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	store := &fakeMaintenance{deletable: 250}
	m := secret.NewMaintainer(store, 7*24*time.Hour, slog.New(slog.DiscardHandler), func() time.Time { return now })

	m.RunOnce(context.Background())

	require.Zero(t, store.deletable)
	require.Len(t, store.cutoffs, 3)
	require.Equal(t, now.Add(-7*24*time.Hour), store.cutoffs[0])
}

func TestMaintenanceWarnsWhenAKeyNearsTheNonceBound(t *testing.T) {
	var logs bytes.Buffer
	store := &fakeMaintenance{usage: map[string]int64{"old": secret.KeyEncryptionWarnThreshold, "new": 5}}
	m := secret.NewMaintainer(store, time.Hour, slog.New(slog.NewTextHandler(&logs, nil)), time.Now)

	m.RunOnce(context.Background())

	require.Contains(t, logs.String(), "rotate the master key")
	require.Contains(t, logs.String(), "key_id=old")
	require.NotContains(t, logs.String(), "key_id=new")
}

func TestMaintenanceLogsAndContinuesOnStoreErrors(t *testing.T) {
	var logs bytes.Buffer
	store := &fakeMaintenance{deletable: 500, err: errors.New("db down")}
	m := secret.NewMaintainer(store, time.Hour, slog.New(slog.NewTextHandler(&logs, nil)), time.Now)

	m.RunOnce(context.Background())

	require.Len(t, store.cutoffs, 1, "a failing purge is not retried in a loop")
	require.Contains(t, logs.String(), "db down")
}
