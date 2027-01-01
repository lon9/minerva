package workloadidentity

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/lon9/minerva/pkg/auditlog"
)

type tokenVerifier interface {
	Verify(tokenString string) (VerifiedToken, error)
}

type bindingLookup interface {
	GetByIssuerSubject(ctx context.Context, issuer, subject string) (Binding, error)
}

// assertionExchanger performs the RFC 7523 JWT Bearer grant against Hydra
// with assertion as the assertion, returning an access token for
// serviceAccountID (ADR-0067).
type assertionExchanger interface {
	Exchange(ctx context.Context, assertion, serviceAccountID string) (AccessToken, error)
}

// ExchangeService implements ExchangeWorkloadIdentityToken.
type ExchangeService struct {
	verifier  tokenVerifier
	bindings  bindingLookup
	exchanger assertionExchanger
	audit     *exchangeAudit
}

// ExchangeOption configures optional ExchangeService collaborators.
type ExchangeOption func(*ExchangeService)

// WithExchangeAudit makes the service record every exchange (DES-10, IMP-70):
// success, denied and error. Exchanges belong to no Project the binding table
// knows, so they are recorded under projectID, the platform scope's fixed
// internal Project, and read back by an Operator. A nil recorder is a no-op.
func WithExchangeAudit(r auditlog.Recorder, projectID string) ExchangeOption {
	return func(s *ExchangeService) {
		if r != nil {
			s.audit = &exchangeAudit{recorder: r, projectID: projectID}
		}
	}
}

func NewExchangeService(verifier tokenVerifier, bindings bindingLookup, exchanger assertionExchanger, opts ...ExchangeOption) *ExchangeService {
	s := &ExchangeService{verifier: verifier, bindings: bindings, exchanger: exchanger}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Exchange verifies projectedToken, resolves its binding and asks Hydra for
// the bound ServiceAccount's access token. Caller-attributable failures all
// return ErrUnauthenticated; an upstream failure is returned wrapped and
// never as ErrUnauthenticated so outages are not mistaken for bad
// credentials.
func (s *ExchangeService) Exchange(ctx context.Context, projectedToken string) (AccessToken, error) {
	verified, err := s.verifier.Verify(projectedToken)
	if err != nil {
		s.audit.denied(ctx, "", VerifiedToken{}, reasonInvalidToken)
		return AccessToken{}, fmt.Errorf("%w: %v", ErrUnauthenticated, err)
	}

	binding, err := s.bindings.GetByIssuerSubject(ctx, verified.Issuer, verified.Subject)
	if errors.Is(err, ErrBindingNotFound) {
		s.audit.denied(ctx, "", verified, reasonNoBinding)
		return AccessToken{}, fmt.Errorf("%w: no binding", ErrUnauthenticated)
	}
	if err != nil {
		s.audit.failed(ctx, Binding{}, verified, reasonBindingLookupFailed)
		return AccessToken{}, fmt.Errorf("workloadidentity: look up binding: %w", err)
	}

	if !slices.Contains(verified.Audience, binding.Audience) {
		s.audit.denied(ctx, binding.ServiceAccountID, verified, reasonAudienceMismatch)
		return AccessToken{}, fmt.Errorf("%w: audience mismatch", ErrUnauthenticated)
	}

	token, err := s.exchanger.Exchange(ctx, projectedToken, binding.ServiceAccountID)
	if err != nil {
		s.audit.failed(ctx, binding, verified, reasonUpstreamFailed)
		return AccessToken{}, fmt.Errorf("workloadidentity: exchange via hydra: %w", err)
	}
	s.audit.succeeded(ctx, binding, verified)
	return token, nil
}
