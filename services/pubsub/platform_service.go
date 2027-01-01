package pubsub

import (
	"context"
	"fmt"
	"strings"
	"uuid"

	"github.com/lon9/minerva/db/pubsubrepo"
	"github.com/lon9/minerva/pkg/apipage"
)

const (
	platformDefaultPageSize = 50
	platformMaxPageSize     = 200
)

// PlatformAccountStore is the slice of pubsubrepo.AccountRepository the
// operator-facing API uses.
type PlatformAccountStore interface {
	ListAll(ctx context.Context, f pubsubrepo.AccountFilter, pageSize int, pageToken string) ([]pubsubrepo.Account, string, error)
	Suspend(ctx context.Context, projectID, reason string) (pubsubrepo.Account, error)
	Resume(ctx context.Context, projectID string) (pubsubrepo.Account, error)
}

// PlatformListInput is the input of ListAllAccounts. Empty fields do not filter.
type PlatformListInput struct {
	ProjectID     string
	SuspendedOnly bool
	PageSize      int
	PageToken     string
}

// PlatformService implements the operator-facing PubSub operations
// (pubsub-service-design.md 6.): cross-project listing and forced suspension.
// It does no authorization; the handler admits trusted system services only.
// Suspension only records intent; the Converger pushes the restricted Account
// JWT, so the block takes effect within one convergence pass.
type PlatformService struct {
	accounts PlatformAccountStore
}

// NewPlatformService wires a PlatformService.
func NewPlatformService(accounts PlatformAccountStore) *PlatformService {
	return &PlatformService{accounts: accounts}
}

// ListAllAccounts pages through live Accounts across Projects.
func (p *PlatformService) ListAllAccounts(ctx context.Context, in PlatformListInput) ([]pubsubrepo.Account, string, error) {
	if in.ProjectID != "" && !isUUID(in.ProjectID) {
		return nil, "", fmt.Errorf("%w: project_id is malformed", ErrInvalidArgument)
	}
	if in.PageToken != "" && !isUUID(in.PageToken) {
		return nil, "", fmt.Errorf("%w: page_token is malformed", ErrInvalidArgument)
	}
	accounts, next, err := p.accounts.ListAll(ctx,
		pubsubrepo.AccountFilter{ProjectID: in.ProjectID, SuspendedOnly: in.SuspendedOnly},
		apipage.Clamp(in.PageSize, platformDefaultPageSize, platformMaxPageSize), in.PageToken)
	return accounts, next, mapRepoError(err)
}

// SuspendAccount force-blocks the Project's Account. The reason is required.
func (p *PlatformService) SuspendAccount(ctx context.Context, projectID, reason string) (pubsubrepo.Account, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return pubsubrepo.Account{}, fmt.Errorf("%w: reason is required", ErrInvalidArgument)
	}
	if !isUUID(projectID) {
		return pubsubrepo.Account{}, fmt.Errorf("%w: project_id is malformed", ErrInvalidArgument)
	}
	a, err := p.accounts.Suspend(ctx, projectID, reason)
	return a, mapRepoError(err)
}

// ResumeAccount lifts a suspension.
func (p *PlatformService) ResumeAccount(ctx context.Context, projectID string) (pubsubrepo.Account, error) {
	if !isUUID(projectID) {
		return pubsubrepo.Account{}, fmt.Errorf("%w: project_id is malformed", ErrInvalidArgument)
	}
	a, err := p.accounts.Resume(ctx, projectID)
	return a, mapRepoError(err)
}

func isUUID(s string) bool {
	_, err := uuid.Parse(s)
	return err == nil
}
