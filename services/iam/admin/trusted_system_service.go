package admin

import (
	"context"
	"errors"
	"fmt"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

// trustedSystemServiceIngestAudiences lists every dedicated ingest JWT
// audience a registered trusted system service's Hydra client is allowed to
// request (ADR-0050 Decision 5, one entry per service with its own ingest
// RPC - originally only the audit log writer's, now also
// pkg/platformevents' for notification-worker). Register grants every entry
// here and Revoke removes every entry; AddClientAudience/RemoveClientAudience
// are both no-ops for an audience already in the wanted state, so adding a
// new ingest audience for a future service is just appending to this slice -
// existing registrations pick it up the next time Register runs (the same
// "register again to retry/upgrade" idempotency the doc comments below
// describe).
var trustedSystemServiceIngestAudiences = []string{
	hydralogin.AuditIngestAudience,
	platformevents.IngestAudience,
}

const (
	defaultTrustedSystemServicePageSize = 50
	maxTrustedSystemServicePageSize     = 200
)

// trustedSystemServiceStore is the subset of
// *repo.TrustedSystemServiceRepository TrustedSystemServiceService needs.
type trustedSystemServiceStore interface {
	Register(ctx context.Context, serviceAccountID, grantedBy, serviceName, operatorEndpoint, serviceGroup string) error
	Revoke(ctx context.Context, serviceAccountID string) error
	SetReceivesOperatorNotifications(ctx context.Context, serviceAccountID string, receives bool) error
	List(ctx context.Context, pageSize int, pageToken string) ([]repo.TrustedSystemService, string, error)
	GetByServiceName(ctx context.Context, serviceName string) (repo.TrustedSystemService, error)
	GetByServiceAccountID(ctx context.Context, serviceAccountID string) (repo.TrustedSystemService, error)
	GrantableRoles(ctx context.Context, serviceName string) ([]string, error)
	SetLifecycle(ctx context.Context, serviceName string, lifecycle repo.ServiceLifecycle) error
	ListLifecycles(ctx context.Context) ([]repo.RegisteredService, error)
}

// trustedSystemServiceTargetStore is the subset of *ServiceAccountService
// Register needs to verify the target service_account_id actually exists
// before registering it as a trusted system service - trustedSystemServiceStore.Register
// itself is a blind idempotent INSERT and would otherwise silently accept
// any UUID (mirrors operatorGrantTargetStore's identical role for
// PlatformOperatorService.Grant).
type trustedSystemServiceTargetStore interface {
	Get(ctx context.Context, id string) (repo.ServiceAccount, error)
}

// trustedSystemServiceClientAudiences is the subset of
// *hydralogin.HydraClient TrustedSystemServiceService needs to grant and
// revoke the dedicated audit ingest audience (ADR-0050 Decision 5) on a
// registered service's Hydra client.
type trustedSystemServiceClientAudiences interface {
	AddClientAudience(ctx context.Context, clientID, audience string) error
	RemoveClientAudience(ctx context.Context, clientID, audience string) error
}

// serviceGroupMembership is the subset of *ServiceGroupService
// TrustedSystemServiceService needs to keep a registered ServiceAccount in its
// service's group (ADR-0098).
type serviceGroupMembership interface {
	Join(ctx context.Context, service, serviceAccountID string) error
	Leave(ctx context.Context, service, serviceAccountID string) error
}

// TrustedSystemServiceService implements IamPlatformAdminService's trusted
// system service registry RPCs (ADR-0025 Decision 3):
// Register/Revoke/List. All are guarded by the Operator claim (ADR-0049) via
// pkg/caller, so an existing Operator must call them.
type TrustedSystemServiceService struct {
	trusted   trustedSystemServiceStore
	accounts  trustedSystemServiceTargetStore
	audiences trustedSystemServiceClientAudiences
	groups    serviceGroupMembership
}

// TrustedSystemServiceOption configures a TrustedSystemServiceService.
type TrustedSystemServiceOption func(*TrustedSystemServiceService)

// WithServiceGroupMembership makes Register and Revoke keep each ServiceAccount
// in its service's group (ADR-0098). Without it, Register refuses a
// registration that names a service_group rather than registering a
// ServiceAccount that nothing authorizes.
func WithServiceGroupMembership(groups serviceGroupMembership) TrustedSystemServiceOption {
	return func(s *TrustedSystemServiceService) { s.groups = groups }
}

// ErrRegistryUpdated is wrapped by the errors Register and Revoke return when
// they fail after the registry write has already happened (the Hydra audience
// update or the account lookup that precedes it). The RPC failed, but the
// service's trust has changed; the audit trail says so rather than reading as an
// attempt that did nothing.
var ErrRegistryUpdated = errors.New("trusted system service registry already updated")

// NewTrustedSystemServiceService wires a TrustedSystemServiceService.
// audiences is required (a nil one panics): Register/Revoke must always be
// able to update the Hydra client's allowed audiences, and silently skipping
// that at request time would leave a revoked service able to mint ingest
// tokens.
func NewTrustedSystemServiceService(trusted trustedSystemServiceStore, accounts trustedSystemServiceTargetStore, audiences trustedSystemServiceClientAudiences, opts ...TrustedSystemServiceOption) *TrustedSystemServiceService {
	if audiences == nil {
		panic("admin: NewTrustedSystemServiceService requires a client audience updater")
	}
	s := &TrustedSystemServiceService{trusted: trusted, accounts: accounts, audiences: audiences}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Register records serviceAccountID as a trusted system service, granted by
// grantedBy, after confirming serviceAccountID actually names an existing
// ServiceAccount. serviceName/operatorEndpoint (ADR-0029/0030) and
// serviceGroup (ADR-0098) are optional - pass "" for any to leave it unset.
// A serviceGroup makes the ServiceAccount a member of that service's group (and
// moves it out of the group it belonged to before, if different). The new status reaches the
// principal's next access token (ADR-0049: the token hook reads the registry
// at issue time).
//
// After the registry write, the service's Hydra client is also allowed to
// request every audience in trustedSystemServiceIngestAudiences (ADR-0050
// Decision 5, extended for pkg/platformevents). The registry is written
// first because it is authoritative: a Hydra failure leaves the service with
// the claim but missing one or more audiences, so it simply cannot mint an
// ingest token for those (fails closed), and the error is returned so the
// operator retries (Register and each audience grant are all idempotent,
// which is also how services registered before an audience existed are
// upgraded - retrying skips the ones already granted). An account with no
// Hydra client can obtain no token at all, so there is no audience to grant.
// A Hydra client deleted out of band is different: Register keeps failing
// after the registry write until the client is recreated, whereas Revoke
// tolerates it.
func (s *TrustedSystemServiceService) Register(ctx context.Context, serviceAccountID, grantedBy, serviceName, operatorEndpoint, serviceGroup string) error {
	if serviceGroup != "" && s.groups == nil {
		return errors.New("admin: register trusted system service: service groups are not configured, cannot authorize a service_group")
	}
	account, err := s.accounts.Get(ctx, serviceAccountID)
	if err != nil {
		return err
	}
	previousGroup, err := s.registeredServiceGroup(ctx, serviceAccountID)
	if err != nil {
		return err
	}
	if err := s.trusted.Register(ctx, serviceAccountID, grantedBy, serviceName, operatorEndpoint, serviceGroup); err != nil {
		return err
	}
	if err := s.moveServiceGroupMembership(ctx, serviceAccountID, previousGroup, serviceGroup); err != nil {
		return fmt.Errorf("trusted system service registered, but updating its service group failed (register again to retry): %w: %w", ErrRegistryUpdated, err)
	}
	if account.HydraClientID == nil || *account.HydraClientID == "" {
		return nil
	}
	for _, audience := range trustedSystemServiceIngestAudiences {
		if err := s.audiences.AddClientAudience(ctx, *account.HydraClientID, audience); err != nil {
			return fmt.Errorf("trusted system service registered, but granting the %s audience failed (register again to retry): %w: %w", audience, ErrRegistryUpdated, err)
		}
	}
	return nil
}

// registeredServiceGroup returns the service group serviceAccountID is currently
// registered with, or "" when it is not registered or has none.
func (s *TrustedSystemServiceService) registeredServiceGroup(ctx context.Context, serviceAccountID string) (string, error) {
	row, err := s.trusted.GetByServiceAccountID(ctx, serviceAccountID)
	if errors.Is(err, repo.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("admin: look up the current registration of %s: %w", serviceAccountID, err)
	}
	if row.ServiceGroup == nil {
		return "", nil
	}
	return *row.ServiceGroup, nil
}

// moveServiceGroupMembership takes serviceAccountID out of from and puts it into
// to; either may be "" and a no-change move does nothing beyond re-joining, which
// keeps a retried Register converging.
func (s *TrustedSystemServiceService) moveServiceGroupMembership(ctx context.Context, serviceAccountID, from, to string) error {
	if from != "" && from != to {
		if err := s.groups.Leave(ctx, from, serviceAccountID); err != nil {
			return err
		}
	}
	if to != "" {
		return s.groups.Join(ctx, to, serviceAccountID)
	}
	return nil
}

// GetByServiceAccountID resolves the registry row of a ServiceAccount: which
// service group it belongs to.
func (s *TrustedSystemServiceService) GetByServiceAccountID(ctx context.Context, serviceAccountID string) (repo.TrustedSystemService, error) {
	return s.trusted.GetByServiceAccountID(ctx, serviceAccountID)
}

// GrantableRoles returns the predefined roles serviceName declared grantable.
func (s *TrustedSystemServiceService) GrantableRoles(ctx context.Context, serviceName string) ([]string, error) {
	return s.trusted.GrantableRoles(ctx, serviceName)
}

// GetByServiceName resolves a trusted system service's operator_endpoint by
// its registered service_name - the "service name -> endpoint" registry
// lookup InitializeServiceCatalog and Project Service's EnableService both
// need.
func (s *TrustedSystemServiceService) GetByServiceName(ctx context.Context, serviceName string) (repo.TrustedSystemService, error) {
	return s.trusted.GetByServiceName(ctx, serviceName)
}

// SetLifecycle stores a service's self-declared lifecycle (ADR-0075).
func (s *TrustedSystemServiceService) SetLifecycle(ctx context.Context, serviceName string, lifecycle repo.ServiceLifecycle) error {
	return s.trusted.SetLifecycle(ctx, serviceName, lifecycle)
}

// ListLifecycles returns every named registry row with its lifecycle.
func (s *TrustedSystemServiceService) ListLifecycles(ctx context.Context) ([]repo.RegisteredService, error) {
	return s.trusted.ListLifecycles(ctx)
}

// Revoke removes serviceAccountID's trusted system service registration.
// Unlike PlatformOperatorService.Revoke there is no "last one" floor
// invariant to enforce (ADR-0025 does not specify one) - it delegates
// straight through to the repository's already-idempotent DELETE. The
// revocation reaches the principal's next access token (ADR-0049).
//
// After the registry write, every audience in
// trustedSystemServiceIngestAudiences is removed from the service's Hydra
// client (ADR-0050 Decision 5, extended for pkg/platformevents). The claim
// goes first, so even if Hydra then fails partway through (and the error is
// returned for the operator to retry) the writer rejects every token issued
// from now on. Tokens issued before the revoke keep their claim and
// audiences until they expire (the writer verifies locally, ADR-0049
// Decision 6), so a revoked service can still ingest for up to one access
// token TTL. A deleted account has no client left to update, so Revoke stays
// idempotent for it; any other lookup failure is returned rather than
// assumed to mean "already gone".
// SetOperatorNotificationRecipient turns delivery of OPERATOR-scope
// notifications to serviceAccountID on or off (ADR-0126). It touches only the
// registry flag: the service account's registration, group and audiences are
// untouched. Returns repo.ErrNotFound if serviceAccountID is not registered.
func (s *TrustedSystemServiceService) SetOperatorNotificationRecipient(ctx context.Context, serviceAccountID string, receives bool) error {
	return s.trusted.SetReceivesOperatorNotifications(ctx, serviceAccountID, receives)
}

func (s *TrustedSystemServiceService) Revoke(ctx context.Context, serviceAccountID string) error {
	previousGroup, err := s.registeredServiceGroup(ctx, serviceAccountID)
	if err != nil {
		return err
	}
	if err := s.trusted.Revoke(ctx, serviceAccountID); err != nil {
		return err
	}
	if err := s.moveServiceGroupMembership(ctx, serviceAccountID, previousGroup, ""); err != nil {
		return fmt.Errorf("trusted system service revoked, but removing it from its service group failed (revoke again to retry): %w: %w", ErrRegistryUpdated, err)
	}
	account, err := s.accounts.Get(ctx, serviceAccountID)
	if errors.Is(err, repo.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("trusted system service revoked, but looking up its account to remove its ingest audiences failed (revoke again to retry): %w: %w", ErrRegistryUpdated, err)
	}
	if account.HydraClientID == nil || *account.HydraClientID == "" {
		return nil
	}
	for _, audience := range trustedSystemServiceIngestAudiences {
		if err := s.audiences.RemoveClientAudience(ctx, *account.HydraClientID, audience); err != nil {
			return fmt.Errorf("trusted system service revoked, but removing the %s audience failed (revoke again to retry): %w: %w", audience, ErrRegistryUpdated, err)
		}
	}
	return nil
}

// List clamps pageSize into [1, maxTrustedSystemServicePageSize] before
// delegating to the repository's keyset pagination.
func (s *TrustedSystemServiceService) List(ctx context.Context, pageSize int, pageToken string) ([]repo.TrustedSystemService, string, error) {
	pageSize = clampPageSize(pageSize, defaultTrustedSystemServicePageSize, maxTrustedSystemServicePageSize)
	return s.trusted.List(ctx, pageSize, pageToken)
}
