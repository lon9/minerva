package ai

import (
	"context"
	"log/slog"

	"github.com/lon9/minerva/db/airepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/caller"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	"github.com/lon9/minerva/proto/paas/ai/v1/aiv1connect"
)

// OperatorConnectServer implements AiOperatorService: the single OPERATOR-scope
// credential, guarded by the is_operator claim (ADR-0017) rather than RBAC.
type OperatorConnectServer struct {
	aiv1connect.UnimplementedAiOperatorServiceHandler
	core   *CredentialCore
	audit  *CredentialAuditor
	logger *slog.Logger
}

// OperatorServerOption configures optional OperatorConnectServer dependencies.
type OperatorServerOption func(*OperatorConnectServer)

// WithOperatorAuditor makes the server record credential operations.
func WithOperatorAuditor(a *CredentialAuditor) OperatorServerOption {
	return func(s *OperatorConnectServer) { s.audit = a }
}

var _ aiv1connect.AiOperatorServiceHandler = (*OperatorConnectServer)(nil)

// NewOperatorConnectServer wires an OperatorConnectServer.
func NewOperatorConnectServer(core *CredentialCore, logger *slog.Logger, opts ...OperatorServerOption) *OperatorConnectServer {
	s := &OperatorConnectServer{core: core, logger: logger}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// requireOperator returns the caller when it carries the is_operator claim.
func requireOperator(ctx context.Context) (caller.Caller, error) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return caller.Caller{}, err
	}
	if err := c.RequireOperator(); err != nil {
		return caller.Caller{}, err
	}
	return c, nil
}

// operatorCredential loads the operator row for id, treating any other
// scope's row as not found.
func (s *OperatorConnectServer) operatorCredential(ctx context.Context, id string) (airepo.Credential, error) {
	cur, err := s.core.store.Get(ctx, id)
	if err != nil {
		return airepo.Credential{}, storeError(ctx, s.logger, "get credential", err)
	}
	if cur.Scope != airepo.ScopeOperator {
		return airepo.Credential{}, storeError(ctx, s.logger, "get credential", airepo.ErrNotFound)
	}
	return cur, nil
}

func (s *OperatorConnectServer) CreateOperatorAiCredential(ctx context.Context, req *aiv1.CreateOperatorAiCredentialRequest) (*aiv1.AiCredential, error) {
	c, err := requireOperator(ctx)
	if err != nil {
		return nil, err
	}
	row, err := s.core.create(ctx, s.logger, airepo.ScopeOperator, "", c.Principal.ID, CredentialInput{
		Provider: req.GetProvider(), BaseURL: req.GetBaseUrl(), APIKey: req.GetApiKey(),
		FastModel: req.GetFastModel(), SmartModel: req.GetSmartModel(),
	})
	if err != nil {
		provider, _ := providerName(req.GetProvider())
		s.audit.recordRejectedVerification(ctx, err, credentialEvent{
			Action: auditActionCredentialCreate, Scope: airepo.ScopeOperator, Provider: provider,
			FastModel: req.GetFastModel(), SmartModel: req.GetSmartModel(),
		})
		return nil, err
	}
	s.audit.record(ctx, eventFor(auditActionCredentialCreate, auditlog.OutcomeSuccess, row))
	return toProto(row), nil
}

func (s *OperatorConnectServer) UpdateOperatorAiCredential(ctx context.Context, req *aiv1.UpdateAiCredentialRequest) (*aiv1.AiCredential, error) {
	if _, err := requireOperator(ctx); err != nil {
		return nil, err
	}
	cur, err := s.operatorCredential(ctx, req.GetAiCredentialId())
	if err != nil {
		return nil, err
	}
	in, err := updateInput(cur, req)
	if err != nil {
		return nil, err
	}
	keyChanged := in.APIKey != ""
	row, err := s.core.update(ctx, s.logger, cur, in)
	if err != nil {
		ev := eventFor(auditActionCredentialUpdate, auditlog.OutcomeError, cur)
		ev.KeyChanged = &keyChanged
		s.audit.recordRejectedVerification(ctx, err, ev)
		return nil, err
	}
	ev := eventFor(auditActionCredentialUpdate, auditlog.OutcomeSuccess, row)
	ev.KeyChanged = &keyChanged
	s.audit.record(ctx, ev)
	return toProto(row), nil
}

func (s *OperatorConnectServer) DeleteOperatorAiCredential(ctx context.Context, req *aiv1.DeleteAiCredentialRequest) (*aiv1.DeleteOperatorAiCredentialResponse, error) {
	if _, err := requireOperator(ctx); err != nil {
		return nil, err
	}
	cur, err := s.operatorCredential(ctx, req.GetAiCredentialId())
	if err != nil {
		return nil, err
	}
	if err := s.core.store.Delete(ctx, cur.ID); err != nil {
		return nil, storeError(ctx, s.logger, "delete credential", err)
	}
	s.audit.record(ctx, eventFor(auditActionCredentialDelete, auditlog.OutcomeSuccess, cur))
	return &aiv1.DeleteOperatorAiCredentialResponse{}, nil
}

func (s *OperatorConnectServer) SetOperatorAiCredentialEnabled(ctx context.Context, req *aiv1.SetAiCredentialEnabledRequest) (*aiv1.AiCredential, error) {
	if _, err := requireOperator(ctx); err != nil {
		return nil, err
	}
	cur, err := s.operatorCredential(ctx, req.GetAiCredentialId())
	if err != nil {
		return nil, err
	}
	row, err := s.core.store.SetEnabled(ctx, cur.ID, req.GetEnabled())
	if err != nil {
		return nil, storeError(ctx, s.logger, "set credential enabled", err)
	}
	s.audit.record(ctx, eventFor(enabledAction(req.GetEnabled()), auditlog.OutcomeSuccess, row))
	return toProto(row), nil
}

func (s *OperatorConnectServer) VerifyOperatorAiCredential(ctx context.Context, req *aiv1.VerifyAiCredentialRequest) (*aiv1.AiCredential, error) {
	if _, err := requireOperator(ctx); err != nil {
		return nil, err
	}
	cur, err := s.operatorCredential(ctx, req.GetAiCredentialId())
	if err != nil {
		return nil, err
	}
	row, err := s.core.verifyStored(ctx, s.logger, cur)
	if err != nil {
		return nil, err
	}
	s.audit.record(ctx, verifyEvent(row))
	return toProto(row), nil
}

func (s *OperatorConnectServer) GetOperatorAiCredential(ctx context.Context, req *aiv1.GetOperatorAiCredentialRequest) (*aiv1.AiCredential, error) {
	if _, err := requireOperator(ctx); err != nil {
		return nil, err
	}
	row, err := s.core.store.GetByScope(ctx, airepo.ScopeOperator, "")
	if err != nil {
		return nil, storeError(ctx, s.logger, "get credential", err)
	}
	return toProto(row), nil
}
