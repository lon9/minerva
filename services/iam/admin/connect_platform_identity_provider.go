package admin

import (
	"context"
	"fmt"
	"slices"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// Platform-scope audit vocabulary for login IdP management (ADR-0120). Metadata
// never carries the client secret: an update only says whether it was replaced.
const (
	auditActionIdentityProviderCreate  = "iam.identityproviders.create"
	auditActionIdentityProviderUpdate  = "iam.identityproviders.update"
	auditActionIdentityProviderEnable  = "iam.identityproviders.enable"
	auditActionIdentityProviderDisable = "iam.identityproviders.disable"
	auditActionIdentityProviderDelete  = "iam.identityproviders.delete"

	auditResourceIdentityProvider = "identity_provider"
)

// platformIdentityProviders is the subset of *IdentityProviderService
// PlatformServer's login IdP RPCs need.
type platformIdentityProviders interface {
	Create(ctx context.Context, in IdentityProviderInput) (repo.IdentityProvider, error)
	Get(ctx context.Context, id string) (repo.IdentityProvider, error)
	Update(ctx context.Context, in IdentityProviderInput) (repo.IdentityProvider, error)
	SetEnabled(ctx context.Context, id string, enabled bool) (repo.IdentityProvider, error)
	Delete(ctx context.Context, id string) error
	List(ctx context.Context) ([]repo.IdentityProvider, error)
}

// WithPlatformIdentityProviders enables the login IdP management RPCs
// (ADR-0120). Without it they return Unimplemented. A nil p is a no-op.
func WithPlatformIdentityProviders(p platformIdentityProviders) PlatformServerOption {
	return func(s *PlatformServer) {
		if p != nil {
			s.identityProviders = p
		}
	}
}

// requireIdentityProviders is the guard shared by every login IdP RPC: the
// caller must be an Operator or a trusted system service (the same guard as the
// other Platform RPCs), and the service must be wired. The caller check
// runs first so a refused caller learns nothing about wiring.
func (s *PlatformServer) requireIdentityProviders(ctx context.Context) (platformIdentityProviders, error) {
	if err := s.requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	if s.identityProviders == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "")
	}
	return s.identityProviders, nil
}

func (s *PlatformServer) CreateIdentityProvider(ctx context.Context, req *iamv1.CreateIdentityProviderRequest) (_ *iamv1.IdentityProvider, err error) {
	rec := s.platformScopeRecord(auditActionIdentityProviderCreate, auditResourceIdentityProvider, req.GetIdentityProviderId())
	rec.metadata = auditMetadata(map[string]any{"type": truncateUTF8(req.GetType(), maxAuditFieldBytes), "enabled": req.GetEnabled()})
	defer s.settleAudit(ctx, &rec, &err)
	providers, err := s.requireIdentityProviders(ctx)
	if err != nil {
		return nil, err
	}
	m := req
	row, err := providers.Create(ctx, IdentityProviderInput{
		ID: m.GetIdentityProviderId(), Type: m.GetType(), DisplayName: m.GetDisplayName(), Issuer: m.GetIssuer(), BaseURL: m.GetBaseUrl(),
		ClientID: m.GetClientId(), ClientSecret: m.GetClientSecret(), Scopes: m.GetScopes(), Enabled: m.GetEnabled(),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return identityProviderToProto(row), nil
}

// identityProviderUpdatable are the fields an update_mask may name; the type is
// fixed at creation.
var identityProviderUpdatable = map[string]bool{
	"display_name": true, "issuer": true, "base_url": true, "client_id": true, "client_secret": true, "scopes": true,
}

// UpdateIdentityProvider changes the fields named in update_mask; every other
// field keeps its stored value. client_secret is only replaced when the mask
// names it (the stored secret is never read back into the request).
func (s *PlatformServer) UpdateIdentityProvider(ctx context.Context, req *iamv1.UpdateIdentityProviderRequest) (_ *iamv1.IdentityProvider, err error) {
	rec := s.platformScopeRecord(auditActionIdentityProviderUpdate, auditResourceIdentityProvider, req.GetIdentityProviderId())
	rec.metadata = auditMetadata(map[string]any{"secret_changed": false})
	defer s.settleAudit(ctx, &rec, &err)
	providers, err := s.requireIdentityProviders(ctx)
	if err != nil {
		return nil, err
	}
	resource := req.GetResource()
	if resource == nil {
		resource = &iamv1.IdentityProvider{}
	}
	paths, err := fieldmask.Resolve(resource, req.GetUpdateMask())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	rec.metadata = auditMetadata(map[string]any{"secret_changed": slices.Contains(paths, "client_secret") && resource.GetClientSecret() != ""})
	cur, err := providers.Get(ctx, req.GetIdentityProviderId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	if err := etag.Check(etag.FromTime(cur.UpdatedAt), resource.GetEtag()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	in := IdentityProviderInput{
		ReadAt: cur.UpdatedAt,
		ID:     cur.ID, DisplayName: cur.DisplayName, Issuer: cur.Issuer, BaseURL: cur.BaseURL,
		ClientID: cur.ClientID, Scopes: cur.Scopes,
	}
	for _, path := range paths {
		if !identityProviderUpdatable[path] {
			return nil, s.connectError(ctx, fmt.Errorf("%w: %q cannot be updated", fieldmask.ErrInvalidMask, path))
		}
		switch path {
		case "display_name":
			in.DisplayName = resource.GetDisplayName()
		case "issuer":
			in.Issuer = resource.GetIssuer()
		case "base_url":
			in.BaseURL = resource.GetBaseUrl()
		case "client_id":
			in.ClientID = resource.GetClientId()
		case "client_secret":
			in.ClientSecret = resource.GetClientSecret()
		case "scopes":
			in.Scopes = resource.GetScopes()
		}
	}
	row, err := providers.Update(ctx, in)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return identityProviderToProto(row), nil
}

func (s *PlatformServer) SetIdentityProviderEnabled(ctx context.Context, req *iamv1.SetIdentityProviderEnabledRequest) (_ *iamv1.IdentityProvider, err error) {
	action := auditActionIdentityProviderDisable
	if req.GetEnabled() {
		action = auditActionIdentityProviderEnable
	}
	rec := s.platformScopeRecord(action, auditResourceIdentityProvider, req.GetIdentityProviderId())
	defer s.settleAudit(ctx, &rec, &err)
	providers, err := s.requireIdentityProviders(ctx)
	if err != nil {
		return nil, err
	}
	row, err := providers.SetEnabled(ctx, req.GetIdentityProviderId(), req.GetEnabled())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return identityProviderToProto(row), nil
}

func (s *PlatformServer) DeleteIdentityProvider(ctx context.Context, req *iamv1.DeleteIdentityProviderRequest) (_ *iamv1.DeleteIdentityProviderResponse, err error) {
	rec := s.platformScopeRecord(auditActionIdentityProviderDelete, auditResourceIdentityProvider, req.GetIdentityProviderId())
	defer s.settleAudit(ctx, &rec, &err)
	providers, err := s.requireIdentityProviders(ctx)
	if err != nil {
		return nil, err
	}
	if err := providers.Delete(ctx, req.GetIdentityProviderId()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.DeleteIdentityProviderResponse{}, nil
}

// ListIdentityProviders is a read, so it is not audited.
func (s *PlatformServer) ListIdentityProviders(ctx context.Context, req *iamv1.ListIdentityProvidersRequest) (*iamv1.ListIdentityProvidersResponse, error) {
	providers, err := s.requireIdentityProviders(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := providers.List(ctx)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*iamv1.IdentityProvider, 0, len(rows))
	for _, r := range rows {
		out = append(out, identityProviderToProto(r))
	}
	return &iamv1.ListIdentityProvidersResponse{Providers: out}, nil
}

// identityProviderToProto maps a row to its API form. The secret fields
// (reference, ciphertext, nonce, key id) are deliberately not part of it.
func identityProviderToProto(p repo.IdentityProvider) *iamv1.IdentityProvider {
	return &iamv1.IdentityProvider{
		IdentityProviderId: p.ID, Type: p.Type, DisplayName: p.DisplayName, Issuer: p.Issuer, BaseUrl: p.BaseURL,
		ClientId: p.ClientID, Scopes: p.Scopes, Enabled: p.Enabled, Source: p.Source,
		CreateTime: timestamppb.New(p.CreatedAt), UpdateTime: timestamppb.New(p.UpdatedAt),
		Etag: etag.FromTime(p.UpdatedAt),
	}
}
