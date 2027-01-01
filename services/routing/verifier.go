package routing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"

	"github.com/lon9/minerva/db/routingrepo"
	"github.com/lon9/minerva/pkg/platformevents"
)

const (
	defaultLeaseBatch    = 50
	defaultLeaseDuration = 2 * time.Minute

	reasonHostnameClaimed = "hostname is claimed by another domain"
)

// VerifierStore is the slice of routingrepo.CustomDomainRepository the
// verification worker uses.
type VerifierStore interface {
	LeaseDue(ctx context.Context, limit int, lease time.Duration) ([]routingrepo.CustomDomain, error)
	FindHolder(ctx context.Context, hostname string) (routingrepo.CustomDomain, error)
	Provision(ctx context.Context, id, observedHolderID string, holderKeepsClaim bool) (*routingrepo.CustomDomain, error)
	RecordCheck(ctx context.Context, id, state string, lastCheck []byte, nextCheckAt time.Time) error
	SetState(ctx context.Context, id, state, reason string, deletedAt *time.Time) error
}

// Realizer makes a verified domain live in (or removes it from) the workload
// cluster, i.e. creates or deletes its CustomDomain CRD. Both must be
// idempotent.
type Realizer interface {
	Realize(ctx context.Context, d routingrepo.CustomDomain) error
	Unrealize(ctx context.Context, d routingrepo.CustomDomain) error
}

// Verifier is the DNS verification worker: it re-checks due domains, advances
// their state, and on first successful verification resolves competing claims
// (ADR-0104 4.) and realizes the CustomDomain CRD. Several replicas may run it
// concurrently; LeaseDue hands each row to one of them.
type Verifier struct {
	Store    VerifierStore
	Checker  *Checker
	Realizer Realizer
	Now      func() time.Time
	// Metrics is optional; nil discards.
	Metrics Metrics
	// Notifications is optional; nil publishes nothing.
	Notifications platformevents.Recorder
	// Audit receives takeover events; nil records nothing.
	Audit auditlog.Recorder

	// BatchSize and Lease default to 50 and 2 minutes.
	BatchSize int
	Lease     time.Duration
}

// RunOnce verifies one batch of due domains and returns how many it handled.
// Resolver failures are logged and leave the domain untouched (it is retried
// when its lease runs out); store and realize failures are returned.
func (v *Verifier) RunOnce(ctx context.Context) (int, error) {
	batch, lease := v.BatchSize, v.Lease
	if batch == 0 {
		batch = defaultLeaseBatch
	}
	if lease == 0 {
		lease = defaultLeaseDuration
	}
	due, err := v.Store.LeaseDue(ctx, batch, lease)
	if err != nil {
		return 0, err
	}
	var errs []error
	for _, d := range due {
		if err := v.verify(ctx, d); err != nil {
			errs = append(errs, fmt.Errorf("verify %s: %w", d.ID, err))
		}
	}
	return len(due), errors.Join(errs...)
}

// Run calls RunOnce every interval until ctx is cancelled, which is a clean
// stop. A failing batch is logged and retried on the next tick: the rows it
// leased come due again when their lease runs out.
func (v *Verifier) Run(ctx context.Context, interval time.Duration) error {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if _, err := v.RunOnce(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "custom domain verification batch failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (v *Verifier) verify(ctx context.Context, d routingrepo.CustomDomain) error {
	age := v.Now().Sub(d.CreatedAt)

	started := time.Now()
	check, err := v.Checker.Check(ctx, d.Hostname, d.VerificationToken)
	elapsed := time.Since(started)
	if err != nil {
		// A DNS outage is not a verdict: keep the state and retry after the lease.
		slog.WarnContext(ctx, "custom domain DNS check failed", "custom_domain_id", d.ID, "error", err)
		v.metrics().Verification(ctx, resultDNSError, elapsed)
		return nil
	}

	state := State(d.State)
	next := AfterCheck(state, check, age)
	if state == StatePendingDNS && next == StateProvisioning {
		result, err := v.provision(ctx, d, check, age)
		if result != "" {
			v.metrics().Verification(ctx, result, elapsed)
		}
		return err
	}
	v.metrics().Verification(ctx, resultFor(state, next), elapsed)
	if err := v.record(ctx, d.ID, next, check, age); err != nil {
		return err
	}
	if state == StateActive && next == StateDNSMisconfigured {
		notifier{rec: v.Notifications}.domainEvent(ctx, notificationEventTypeDNSMisconfigured, d.ProjectID, d.ID, d.Hostname)
	}
	return nil
}

func (v *Verifier) metrics() Metrics {
	if v.Metrics == nil {
		return nopMetrics{}
	}
	return v.Metrics
}

// provision claims the hostname for a verified domain and realizes it. result
// is what to report, or "" when the claim was deferred and the domain will be
// checked again.
func (v *Verifier) provision(ctx context.Context, d routingrepo.CustomDomain, check DomainCheck, age time.Duration) (result string, err error) {
	observed, keeps, ok := v.observeHolder(ctx, d.Hostname)
	if !ok {
		return "", nil
	}

	released, err := v.Store.Provision(ctx, d.ID, observed, keeps)
	switch {
	case errors.Is(err, routingrepo.ErrHostnameHeld):
		// Do not reveal who holds it. Keep polling: the claim goes through as
		// soon as the holder's TXT disappears.
		if err := v.Store.SetState(ctx, d.ID, string(StatePendingDNS), reasonHostnameClaimed, nil); err != nil {
			return "", err
		}
		return resultHeld, v.record(ctx, d.ID, StatePendingDNS, check, age)
	case errors.Is(err, routingrepo.ErrHolderChanged), errors.Is(err, routingrepo.ErrInvalidState):
		// State moved underneath us; the next lease re-evaluates.
		slog.InfoContext(ctx, "custom domain provision deferred", "custom_domain_id", d.ID, "reason", err)
		return "", nil
	case err != nil:
		return "", err
	}

	if err := v.record(ctx, d.ID, StateProvisioning, check, age); err != nil {
		return "", err
	}
	if released != nil {
		meta := auditMetadata(map[string]string{"hostname": d.Hostname})
		recordSystem(ctx, v.Audit, d.ProjectID, auditActionDomainTakeOver, d.ID, meta)
		recordSystem(ctx, v.Audit, released.ProjectID, auditActionDomainTakenOver, released.ID, meta)
		if err := v.Realizer.Unrealize(ctx, *released); err != nil {
			return resultVerified, fmt.Errorf("unrealize taken-over domain %s: %w", released.ID, err)
		}
	}
	// On failure the row stays PROVISIONING; the CRD sync (design 4. step 3)
	// re-applies it, since Realize is idempotent.
	if err := v.Realizer.Realize(ctx, d); err != nil {
		return resultVerified, fmt.Errorf("realize: %w", err)
	}
	return resultVerified, nil
}

func (v *Verifier) observeHolder(ctx context.Context, hostname string) (holderID string, keeps, ok bool) {
	holder, err := v.Store.FindHolder(ctx, hostname)
	if errors.Is(err, routingrepo.ErrNotFound) {
		return "", false, true
	}
	if err != nil {
		slog.WarnContext(ctx, "custom domain holder lookup failed", "hostname", hostname, "error", err)
		return "", false, false
	}
	keeps, err = v.Checker.TXTPresent(ctx, holder.Hostname, holder.VerificationToken)
	if err != nil {
		slog.WarnContext(ctx, "custom domain holder TXT check failed", "hostname", hostname, "error", err)
		return "", false, false
	}
	return holder.ID, keeps, true
}

func (v *Verifier) record(ctx context.Context, id string, state State, check DomainCheck, age time.Duration) error {
	raw, err := json.Marshal(check)
	if err != nil {
		return fmt.Errorf("marshal check: %w", err)
	}
	return v.Store.RecordCheck(ctx, id, string(state), raw, v.Now().Add(NextCheckDelay(state, age)))
}
