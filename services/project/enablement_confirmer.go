package project

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// EnablementConfirmInterval is how often pending enablements are relayed and
// checked. It is shorter than StateRelayInterval so that a caller watching the
// state does not wait for the next relay tick.
const EnablementConfirmInterval = time.Second

// propagationStore is the subset of *projectrepo.ServiceEnablementRepository
// EnablementConfirmer needs.
type propagationStore interface {
	ListPendingPropagation(ctx context.Context, limit int) ([]string, error)
	MarkPropagated(ctx context.Context, projectID string, appliedVersion int64, at time.Time) error
}

// appliedVersions reports the services_version IAM holds for a Project.
type appliedVersions interface {
	AppliedServicesVersion(ctx context.Context, projectID string) (version int64, found bool, err error)
}

// EnablementConfirmer records when IAM has applied each enablement, which is
// what turns it from ENABLING into ACTIVE (PXV-14). While any is pending it
// publishes without waiting for the relay and asks IAM what it has applied.
type EnablementConfirmer struct {
	store propagationStore
	iam   appliedVersions
	relay func(context.Context) error
}

func NewEnablementConfirmer(store propagationStore, iam appliedVersions, relay func(context.Context) error) *EnablementConfirmer {
	return &EnablementConfirmer{store: store, iam: iam, relay: relay}
}

// Confirm runs one pass. A Project that fails is retried by the next one.
func (c *EnablementConfirmer) Confirm(ctx context.Context) error {
	pending, err := c.store.ListPendingPropagation(ctx, relayBatchSize)
	if err != nil {
		return fmt.Errorf("project: list pending enablements: %w", err)
	}
	if len(pending) == 0 {
		return nil
	}
	var errs []error
	if err := c.relay(ctx); err != nil {
		errs = append(errs, err)
	}
	for _, projectID := range pending {
		version, found, err := c.iam.AppliedServicesVersion(ctx, projectID)
		if err == nil && found {
			err = c.store.MarkPropagated(ctx, projectID, version, time.Now())
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("project: confirm enablements of %s: %w", projectID, err))
		}
	}
	return errors.Join(errs...)
}

// Run confirms every EnablementConfirmInterval until ctx is cancelled.
func (c *EnablementConfirmer) Run(ctx context.Context, logger *slog.Logger) {
	tick := time.NewTicker(EnablementConfirmInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := c.Confirm(ctx); err != nil && ctx.Err() == nil {
				logger.Warn("project: confirming enablements failed", "error", err)
			}
		}
	}
}

// IAMAppliedServices reads IAM's applied services_version through
// IamPlatformAdminService.
type IAMAppliedServices struct {
	client iamv1.IamPlatformAdminServiceClient
}

func NewIAMAppliedServices(client iamv1.IamPlatformAdminServiceClient) *IAMAppliedServices {
	return &IAMAppliedServices{client: client}
}

func (a *IAMAppliedServices) AppliedServicesVersion(ctx context.Context, projectID string) (int64, bool, error) {
	resp, err := a.client.GetAppliedProjectServices(ctx, &iamv1.GetAppliedProjectServicesRequest{ProjectId: projectID})
	if err != nil {
		return 0, false, err
	}
	return resp.GetServicesVersion(), resp.GetFound(), nil
}
