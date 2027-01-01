package routing

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lon9/minerva/db/routingrepo"
	"github.com/lon9/minerva/pkg/apipage"
)

// PlatformStore is the slice of routingrepo.CustomDomainRepository the
// operator-facing API uses: cross-project reads and state changes.
type PlatformStore interface {
	GetByID(ctx context.Context, id string) (routingrepo.CustomDomain, error)
	ListAll(ctx context.Context, f routingrepo.AllFilter, pageSize int, pageToken string) ([]routingrepo.CustomDomain, string, error)
	SetState(ctx context.Context, id, state, reason string, deletedAt *time.Time) error
}

// BlockStore is the slice of routingrepo.BlockedHostnameRepository the
// operator-facing API uses. It also satisfies Blocklist, so a claim and the
// operator see the same list.
type BlockStore interface {
	Blocklist
	Block(ctx context.Context, hostname, reason string) (routingrepo.BlockedHostname, error)
	Unblock(ctx context.Context, hostname string) error
	List(ctx context.Context, pageSize int, pageToken string) ([]routingrepo.BlockedHostname, string, error)
}

// PlatformListInput is the input of ListAllCustomDomains. Empty fields do not
// filter; an empty State lists the live states.
type PlatformListInput struct {
	Hostname  string
	ProjectID string
	State     State
	PageSize  int
	PageToken string
}

// PlatformService implements the operator-facing custom domain operations
// (routing-service-design.md 6.): cross-project search, forced release and the
// hostname blocklist. It does no authorization; the handler admits trusted
// system services only.
type PlatformService struct {
	Store    PlatformStore
	Blocks   BlockStore
	Realizer Realizer
	Policy   HostnamePolicy
	// Views renders rows the way the tenant API does.
	Views *Service
	Now   func() time.Time
}

// ListAllCustomDomains searches live domains across every project.
func (p *PlatformService) ListAllCustomDomains(ctx context.Context, in PlatformListInput) ([]DomainView, string, error) {
	filter := routingrepo.AllFilter{ProjectID: in.ProjectID, State: string(in.State)}
	if in.ProjectID != "" && !isUUID(in.ProjectID) {
		return nil, "", invalidArgument("project_id is malformed")
	}
	if in.PageToken != "" && !isUUID(in.PageToken) {
		return nil, "", invalidArgument("page_token is malformed")
	}
	if in.Hostname != "" {
		hostname, err := p.Policy.Normalize(in.Hostname)
		if err != nil {
			return nil, "", err
		}
		filter.Hostname = hostname
	}
	rows, next, err := p.Store.ListAll(ctx, filter, apipage.Clamp(in.PageSize, defaultPageSize, maxPageSize), in.PageToken)
	if err != nil {
		return nil, "", err
	}
	views := make([]DomainView, len(rows))
	for i, row := range rows {
		if views[i], err = p.Views.baseView(ctx, row); err != nil {
			return nil, "", err
		}
	}
	return views, next, nil
}

// ForceReleaseCustomDomain takes a domain out of service for abuse handling:
// the CustomDomain CRD (and with it the route) goes first, then the claim is
// RELEASED with the reason. A domain that was never served has no CRD to
// remove. Releasing a released domain is a no-op that keeps the first reason.
func (p *PlatformService) ForceReleaseCustomDomain(ctx context.Context, domainID, reason string) (DomainView, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return DomainView{}, invalidArgument("reason is required")
	}
	if !isUUID(domainID) {
		return DomainView{}, ErrDomainNotFound
	}
	row, err := p.Store.GetByID(ctx, domainID)
	if errors.Is(err, routingrepo.ErrNotFound) {
		return DomainView{}, ErrDomainNotFound
	}
	if err != nil {
		return DomainView{}, err
	}
	now := p.Now()
	switch State(row.State) {
	case StateReleased:
		return p.Views.view(ctx, row)
	case StatePendingDNS, StateExpired:
		if err := p.Store.SetState(ctx, row.ID, string(StateReleased), reason, &now); err != nil {
			return DomainView{}, err
		}
	default:
		if err := p.Store.SetState(ctx, row.ID, string(StateDeleting), reason, nil); err != nil {
			return DomainView{}, err
		}
		if err := p.Realizer.Unrealize(ctx, row); err != nil {
			return DomainView{}, fmt.Errorf("routing: remove custom domain %s from the cluster: %w", row.ID, err)
		}
		if err := p.Store.SetState(ctx, row.ID, string(StateReleased), reason, &now); err != nil {
			return DomainView{}, err
		}
	}
	released, err := p.Store.GetByID(ctx, row.ID)
	if err != nil {
		return DomainView{}, err
	}
	return p.Views.view(ctx, released)
}

// BlockHostname makes new claims on hostname fail with ErrHostnameBlocked. The
// match is exact, and domains that already hold the name are untouched (use
// ForceReleaseCustomDomain for those).
func (p *PlatformService) BlockHostname(ctx context.Context, hostname, reason string) (routingrepo.BlockedHostname, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return routingrepo.BlockedHostname{}, invalidArgument("reason is required")
	}
	normalized, err := p.Policy.Normalize(hostname)
	if err != nil {
		return routingrepo.BlockedHostname{}, err
	}
	return p.Blocks.Block(ctx, normalized, reason)
}

// UnblockHostname removes hostname from the blocklist; unknown names are a no-op.
func (p *PlatformService) UnblockHostname(ctx context.Context, hostname string) error {
	normalized, err := p.Policy.Normalize(hostname)
	if err != nil {
		return err
	}
	return p.Blocks.Unblock(ctx, normalized)
}

// ListBlockedHostnames pages through the blocklist ordered by hostname.
func (p *PlatformService) ListBlockedHostnames(ctx context.Context, pageSize int, pageToken string) ([]routingrepo.BlockedHostname, string, error) {
	return p.Blocks.List(ctx, apipage.Clamp(pageSize, defaultPageSize, maxPageSize), pageToken)
}
