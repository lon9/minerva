package routing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"

	"github.com/lon9/minerva/db/routingrepo"
	"github.com/lon9/minerva/pkg/platformevents"
)

const (
	syncPageSize = 100

	reasonTargetDeleted = "the target was deleted"

	// ProvisioningTimeout is how long a domain may stay in PROVISIONING before
	// it is reported FAILED. cert-manager keeps retrying with a backoff that
	// tops out around half an hour, so an hour covers transient ACME and
	// propagation hiccups; a FAILED domain still becomes ACTIVE if issuance
	// later succeeds.
	ProvisioningTimeout = time.Hour

	// ExpiryNoticeWindow is how close to expiry a certificate must be before its
	// owner is told. cert-manager starts renewing about 30 days out and retries,
	// so a certificate still this close to lapsing means renewal has been failing.
	ExpiryNoticeWindow = 14 * 24 * time.Hour

	reasonProvisioningTimedOut = "the certificate was not issued in time"
)

// Realization is what the workload cluster reports about a domain's
// CustomDomain CRD.
type Realization struct {
	// Exists is false once the CRD (and with it routing-controller's finalizer
	// cleanup) is gone.
	Exists bool
	// Ready means routing-controller reports both the certificate and the route
	// ready for the CRD's current generation.
	Ready bool
	// FailureMessage is why the certificate is not ready, as routing-controller
	// reports it; empty when it reports nothing.
	FailureMessage string
	// NotAfter is when the issued certificate expires; nil before the first issuance.
	NotAfter *time.Time
}

// RealizationReader reads a domain's Realization from its cluster.
type RealizationReader interface {
	Realization(ctx context.Context, d routingrepo.CustomDomain) (Realization, error)
}

// SyncStore is the slice of routingrepo.CustomDomainRepository the Syncer uses.
type SyncStore interface {
	ListAll(ctx context.Context, f routingrepo.AllFilter, pageSize int, pageToken string) ([]routingrepo.CustomDomain, string, error)
	// TransitionState moves a domain from one state to another and reports
	// whether it did; a domain that has left from in the meantime is not touched.
	TransitionState(ctx context.Context, id, from, to, reason string, deletedAt *time.Time) (bool, error)
	// MarkExpiryNotified reports true only for the call that first recorded notAfter.
	MarkExpiryNotified(ctx context.Context, id string, notAfter time.Time) (bool, error)
}

// Syncer reconciles the Postgres rows with the CustomDomain CRDs they describe
// (design 4. step 3, 5.): PROVISIONING becomes ACTIVE once routing-controller
// reports the domain ready, DELETING becomes RELEASED once the CRD is gone, and
// domains whose Application no longer exists are released. Every step is
// idempotent, so several replicas may run it side by side.
type Syncer struct {
	Store    SyncStore
	Reader   RealizationReader
	Realizer Realizer
	Targets  TargetDirectory
	Now      func() time.Time
	// Notifications receives custom_domain.failed; nil publishes nothing.
	Notifications platformevents.Recorder
	// Audit receives custom_domain.activate; nil records nothing.
	Audit auditlog.Recorder
}

// SyncOnce advances PROVISIONING and DELETING domains. One failing domain does
// not stop the others; the errors are joined.
func (s *Syncer) SyncOnce(ctx context.Context) error {
	var errs []error
	errs = append(errs, s.each(ctx, StateProvisioning, s.syncProvisioning)...)
	errs = append(errs, s.each(ctx, StateFailed, s.syncProvisioning)...)
	errs = append(errs, s.each(ctx, StateDeleting, s.syncDeleting)...)
	return errors.Join(errs...)
}

// SweepOnce releases domains whose Application is gone. It asks every served
// domain's cluster, so it is meant to run less often than SyncOnce. A lookup
// that fails for any reason other than "not found" keeps the claim: a cluster
// outage must never release anybody's hostname.
func (s *Syncer) SweepOnce(ctx context.Context) error {
	var errs []error
	for _, st := range []State{StateProvisioning, StateActive, StateDNSMisconfigured, StateFailed} {
		errs = append(errs, s.each(ctx, st, s.sweepTarget)...)
	}
	return errors.Join(errs...)
}

// NoticeOnce tells the owner of every ACTIVE domain whose certificate is within
// ExpiryNoticeWindow of expiring, once per certificate, and writes the CRD again
// for an ACTIVE domain that has lost it. It asks every ACTIVE domain's cluster,
// so it runs on the sweep schedule.
func (s *Syncer) NoticeOnce(ctx context.Context) error {
	return errors.Join(s.each(ctx, StateActive, s.noticeExpiry)...)
}

func (s *Syncer) noticeExpiry(ctx context.Context, d routingrepo.CustomDomain) error {
	r, err := s.Reader.Realization(ctx, d)
	if err != nil {
		return err
	}
	if !r.Exists {
		// Postgres is the source of truth: an ACTIVE domain whose CRD vanished (a restored etcd,
		// a manual delete) would otherwise stay ACTIVE with no route. Realize is idempotent.
		return s.Realizer.Realize(ctx, d)
	}
	if r.NotAfter == nil || r.NotAfter.Sub(s.Now()) >= ExpiryNoticeWindow {
		return nil
	}
	marked, err := s.Store.MarkExpiryNotified(ctx, d.ID, *r.NotAfter)
	if err == nil && marked {
		notifier{rec: s.Notifications}.domainEvent(ctx, notificationEventTypeCertificateExpiring, d.ProjectID, d.ID, d.Hostname)
	}
	return err
}

// Run calls SyncOnce every syncInterval and SweepOnce every sweepInterval until
// ctx is cancelled, which is a clean stop. Failures are logged and retried on
// the next tick.
func (s *Syncer) Run(ctx context.Context, syncInterval, sweepInterval time.Duration) error {
	syncTick, sweepTick := time.NewTicker(syncInterval), time.NewTicker(sweepInterval)
	defer syncTick.Stop()
	defer sweepTick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-syncTick.C:
			if err := s.SyncOnce(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "custom domain sync failed", "error", err)
			}
		case <-sweepTick.C:
			if err := s.SweepOnce(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "custom domain sweep failed", "error", err)
			}
			if err := s.NoticeOnce(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "custom domain expiry notice failed", "error", err)
			}
		}
	}
}

// each pages through every domain in state and applies fn, collecting errors.
func (s *Syncer) each(ctx context.Context, state State, fn func(context.Context, routingrepo.CustomDomain) error) []error {
	var errs []error
	for token := ""; ; {
		page, next, err := s.Store.ListAll(ctx, routingrepo.AllFilter{State: string(state)}, syncPageSize, token)
		if err != nil {
			return append(errs, fmt.Errorf("list %s domains: %w", state, err))
		}
		for _, d := range page {
			if err := fn(ctx, d); err != nil {
				errs = append(errs, fmt.Errorf("domain %s: %w", d.ID, err))
			}
		}
		if next == "" {
			return errs
		}
		token = next
	}
}

func (s *Syncer) syncProvisioning(ctx context.Context, d routingrepo.CustomDomain) error {
	r, err := s.Reader.Realization(ctx, d)
	if err != nil {
		return err
	}
	switch {
	case !r.Exists:
		// The verifier's Realize failed after the row moved on; Realize is idempotent.
		return s.Realizer.Realize(ctx, d)
	case r.Ready:
		moved, err := s.Store.TransitionState(ctx, d.ID, d.State, string(StateActive), "", nil)
		if err == nil && moved {
			recordSystem(ctx, s.Audit, d.ProjectID, auditActionDomainActivate, d.ID, auditMetadata(map[string]string{"hostname": d.Hostname}))
		}
		return err
	case State(d.State) == StateProvisioning && s.provisioningTimedOut(d):
		reason := r.FailureMessage
		if reason == "" {
			reason = reasonProvisioningTimedOut
		}
		moved, err := s.Store.TransitionState(ctx, d.ID, d.State, string(StateFailed), reason, nil)
		if err == nil && moved {
			notifier{rec: s.Notifications}.domainEvent(ctx, notificationEventTypeFailed, d.ProjectID, d.ID, d.Hostname)
		}
		return err
	}
	return nil
}

func (s *Syncer) provisioningTimedOut(d routingrepo.CustomDomain) bool {
	return d.VerifiedAt != nil && s.Now().Sub(*d.VerifiedAt) >= ProvisioningTimeout
}

func (s *Syncer) syncDeleting(ctx context.Context, d routingrepo.CustomDomain) error {
	r, err := s.Reader.Realization(ctx, d)
	if err != nil {
		return err
	}
	if r.Exists {
		// An earlier Unrealize failed, or the finalizer is still working; deleting again is harmless.
		return s.Realizer.Unrealize(ctx, d)
	}
	return s.release(ctx, d)
}

func (s *Syncer) sweepTarget(ctx context.Context, d routingrepo.CustomDomain) error {
	_, err := s.Targets.Lookup(ctx, d.ProjectID, d.EnvironmentID, Target{Kind: d.TargetKind, ID: d.TargetID})
	if !errors.Is(err, ErrTargetNotFound) {
		// Present, a worker, or unknown: only a definite "not found" releases.
		if err != nil && !errors.Is(err, ErrNotWebApplication) && !errors.Is(err, ErrInvalidState) {
			return err
		}
		return nil
	}
	// Remove the route before freeing the hostname for other claimants: the row
	// goes to DELETING and syncDeleting releases it once the CRD, and with it
	// routing-controller's finalizer cleanup, is really gone.
	if err := s.Realizer.Unrealize(ctx, d); err != nil {
		return err
	}
	_, err = s.Store.TransitionState(ctx, d.ID, d.State, string(StateDeleting), reasonTargetDeleted, nil)
	return err
}

func (s *Syncer) release(ctx context.Context, d routingrepo.CustomDomain) error {
	now := s.Now()
	_, err := s.Store.TransitionState(ctx, d.ID, string(StateDeleting), string(StateReleased), d.FailureReason, &now)
	return err
}
