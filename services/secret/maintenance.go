package secret

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// KeyEncryptionWarnThreshold is 1/100 of the number of random 96-bit nonces one
// AES-GCM key may safely use. Past it, move to a new key generation (ADR-0153
// Risks).
const KeyEncryptionWarnThreshold int64 = 40_000_000

// purgeBatch bounds one DELETE statement of the purge.
const purgeBatch = 100

// MaintenanceStore is what the background work needs.
type MaintenanceStore interface {
	PurgeDeleted(ctx context.Context, cutoff time.Time, limit int) (int, error)
	KeyUsage(ctx context.Context) (map[string]int64, error)
}

// Maintainer purges secrets whose grace period has passed and watches the
// encryption count of each master key. Every replica may run it: the purge skips
// rows another replica holds.
type Maintainer struct {
	store  MaintenanceStore
	grace  time.Duration
	logger *slog.Logger
	now    func() time.Time
}

// NewMaintainer wires a Maintainer; now is time.Now outside tests.
func NewMaintainer(store MaintenanceStore, grace time.Duration, logger *slog.Logger, now func() time.Time) *Maintainer {
	return &Maintainer{store: store, grace: grace, logger: logger, now: now}
}

// Run calls RunOnce now and every interval until ctx ends.
func (m *Maintainer) Run(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		m.RunOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// RunOnce purges everything that is due and warns about worn keys. Errors are
// logged; the next run tries again.
func (m *Maintainer) RunOnce(ctx context.Context) {
	cutoff, total := m.now().Add(-m.grace), 0
	for ctx.Err() == nil {
		n, err := m.store.PurgeDeleted(ctx, cutoff, purgeBatch)
		total += n
		if err != nil {
			m.logger.ErrorContext(ctx, "secret: purge deleted secrets", "error", err)
			break
		}
		if n < purgeBatch {
			break
		}
	}
	if total > 0 {
		m.logger.InfoContext(ctx, "secret: purged deleted secrets", "count", total)
	}
	usage, err := m.store.KeyUsage(ctx)
	if err != nil {
		m.logger.ErrorContext(ctx, "secret: read key usage", "error", err)
		return
	}
	for keyID, n := range usage {
		if n >= KeyEncryptionWarnThreshold {
			m.logger.WarnContext(ctx, "secret: rotate the master key: it is nearing the random-nonce bound",
				"key_id", keyID, "encryptions", n, "threshold", KeyEncryptionWarnThreshold)
		}
	}
}

// RegisterKeyUsageGauge exports minerva.secret.key.encryptions, the number of
// encryptions made with each master-key generation.
func RegisterKeyUsageGauge(meter metric.Meter, store MaintenanceStore, logger *slog.Logger) error {
	_, err := meter.Int64ObservableGauge("minerva.secret.key.encryptions",
		metric.WithDescription("Encryptions made with each master-key generation"),
		metric.WithInt64Callback(func(ctx context.Context, o metric.Int64Observer) error {
			usage, err := store.KeyUsage(ctx)
			if err != nil {
				logger.WarnContext(ctx, "secret: read key usage for the gauge", "error", err)
				return nil
			}
			for keyID, n := range usage {
				o.Observe(n, metric.WithAttributes(attribute.String("key_id", keyID)))
			}
			return nil
		}))
	if err != nil {
		return fmt.Errorf("secret: register key usage gauge: %w", err)
	}
	return nil
}
