package ai

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/lon9/minerva/pkg/connecterr"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/airepo"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/llm"
	"github.com/lon9/minerva/pkg/secretbox"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
)

// CredentialStore is the subset of airepo.CredentialRepository the credential
// RPCs use.
type CredentialStore interface {
	Create(ctx context.Context, in airepo.NewCredential) (airepo.Credential, error)
	Get(ctx context.Context, id string) (airepo.Credential, error)
	GetByScope(ctx context.Context, scope, scopeID string) (airepo.Credential, error)
	Update(ctx context.Context, id string, in airepo.UpdateCredential, expected airepo.Credential) (airepo.Credential, error)
	SetEnabled(ctx context.Context, id string, enabled bool) (airepo.Credential, error)
	RecordVerification(ctx context.Context, id string, verifiedAt *time.Time, lastError string) (airepo.Credential, error)
	Delete(ctx context.Context, id string) error
}

// SecretKeys seals and opens API keys (satisfied by *secretbox.Keyring).
type SecretKeys interface {
	Seal(plaintext, aad []byte) (secretbox.Sealed, error)
	Open(s secretbox.Sealed, aad []byte) ([]byte, error)
}

// VerifyTarget is one connectivity probe: a minimal request to Model using
// APIKey. Provider is the stored provider name (airepo.Provider*).
type VerifyTarget struct {
	Provider string
	BaseURL  string
	APIKey   string
	Model    string
}

// Verifier checks that a credential works against its provider. The error is
// shown to the user (after the key is redacted and the text truncated), so it
// should say why the provider refused, not carry request bodies.
type Verifier interface {
	Verify(ctx context.Context, target VerifyTarget) error
}

const (
	// verifyTimeout bounds all probes of one create/update/verify call.
	verifyTimeout = 120 * time.Second
	// maxLastErrorBytes caps the stored and returned verification failure text.
	maxLastErrorBytes = 500
	redactedKey       = "[redacted]"
)

// CredentialInput is the caller-supplied part of a credential. APIKey is empty
// on an update that keeps the stored key.
type CredentialInput struct {
	Provider   aiv1.AiProvider
	BaseURL    string
	APIKey     string
	FastModel  string
	SmartModel string
}

// CredentialCore holds the credential logic shared by the tenant AiService and
// the operator AiOperatorService. It performs no authorization: each server
// authorizes the caller for the credential's scope first.
type CredentialCore struct {
	store     CredentialStore
	keys      SecretKeys
	endpoints EndpointPolicy
	verifier  Verifier
	now       func() time.Time
}

// NewCredentialCore wires a CredentialCore. endpoints vets every base_url and
// verifier probes the provider before a credential is saved.
func NewCredentialCore(store CredentialStore, keys SecretKeys, endpoints EndpointPolicy, verifier Verifier) *CredentialCore {
	return &CredentialCore{store: store, keys: keys, endpoints: endpoints, verifier: verifier, now: time.Now}
}

// prepare validates in, vets its base_url against the endpoint policy and
// normalizes the API key (trimmed, size-limited). It returns the provider's
// stored name and the input with the normalized key.
func (c *CredentialCore) prepare(ctx context.Context, in CredentialInput) (string, CredentialInput, error) {
	provider, err := validate(in)
	if err != nil {
		return "", in, err
	}
	if in.BaseURL != "" {
		if err := c.endpoints.Check(ctx, in.BaseURL); err != nil {
			return "", in, invalid("%s", err.Error())
		}
	}
	if in.APIKey, err = normalizeAPIKey(in.APIKey); err != nil {
		return "", in, err
	}
	return provider, in, nil
}

func providerName(p aiv1.AiProvider) (string, bool) {
	switch p {
	case aiv1.AiProvider_AI_PROVIDER_ANTHROPIC:
		return airepo.ProviderAnthropic, true
	case aiv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE:
		return airepo.ProviderOpenAICompatible, true
	default:
		return "", false
	}
}

func providerProto(name string) aiv1.AiProvider {
	switch name {
	case airepo.ProviderAnthropic:
		return aiv1.AiProvider_AI_PROVIDER_ANTHROPIC
	case airepo.ProviderOpenAICompatible:
		return aiv1.AiProvider_AI_PROVIDER_OPENAI_COMPATIBLE
	default:
		return aiv1.AiProvider_AI_PROVIDER_UNSPECIFIED
	}
}

func scopeProto(name string) aiv1.AiCredentialScope {
	switch name {
	case airepo.ScopeOperator:
		return aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_OPERATOR
	case airepo.ScopeOrganization:
		return aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_ORGANIZATION
	case airepo.ScopeProject:
		return aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_PROJECT
	default:
		return aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_UNSPECIFIED
	}
}

// toProto converts a row to the API message. The sealed key is reduced to the
// api_key_set flag; nothing of it is returned.
func toProto(c airepo.Credential) *aiv1.AiCredential {
	out := &aiv1.AiCredential{
		AiCredentialId: c.ID,
		Scope:          scopeProto(c.Scope),
		ScopeId:        c.ScopeID,
		Provider:       providerProto(c.Provider),
		BaseUrl:        c.BaseURL,
		ApiKeySet:      len(c.Secret.Ciphertext) > 0,
		FastModel:      c.FastModel,
		SmartModel:     c.SmartModel,
		Enabled:        c.Enabled,
		LastError:      c.LastError,
		CreatedBy:      c.CreatedBy,
		CreateTime:     timestamppb.New(c.CreatedAt),
		Etag:           CredentialETag(c),
		UpdateTime:     timestamppb.New(c.UpdatedAt),
		Warnings:       modelWarnings(c.Provider, c.FastModel, c.SmartModel),
	}
	if c.LastVerifiedAt != nil {
		out.LastVerifyTime = timestamppb.New(*c.LastVerifiedAt)
	}
	return out
}

// modelWarnings lists capability notices for the distinct models in use.
func modelWarnings(provider string, models ...string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range models {
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, llm.Warnings(provider, m)...)
	}
	return out
}

func invalid(format string, args ...any) error {
	return connecterr.Cause(connect.CodeInvalidArgument, fmt.Errorf("ai: "+format, args...))
}

// validate checks the provider/base_url/model combination (the same rules the
// table's CHECK constraints enforce, reported as InvalidArgument up front) and
// returns the provider's stored name.
func validate(in CredentialInput) (string, error) {
	provider, ok := providerName(in.Provider)
	if !ok {
		return "", invalid("provider must be anthropic or openai_compatible")
	}
	if provider == airepo.ProviderOpenAICompatible && in.BaseURL == "" {
		return "", invalid("base_url is required for openai_compatible")
	}
	if in.FastModel == "" || in.SmartModel == "" {
		return "", invalid("fast_model and smart_model must not be empty")
	}
	return provider, nil
}

// storeError maps a repository error to a Connect error. Unexpected errors are
// logged and reduced to a generic Internal error so no driver detail reaches
// the caller.
func storeError(ctx context.Context, logger *slog.Logger, op string, err error) error {
	switch {
	case errors.Is(err, etag.ErrMismatch):
		return connecterr.Cause(connect.CodeAborted, fmt.Errorf("ai: %w", err))
	case errors.Is(err, airepo.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, "ai: credential not found")
	case errors.Is(err, airepo.ErrScopeTaken):
		return connect.NewError(connect.CodeAlreadyExists, "ai: this scope already has a credential")
	case errors.Is(err, airepo.ErrInvalid):
		return connect.NewError(connect.CodeInvalidArgument, "ai: credential rejected by the store")
	default:
		logger.ErrorContext(ctx, "ai: credential store failure", "op", op, "error", err)
		return connect.Errorf(connect.CodeInternal, "ai: %s failed", op)
	}
}

// create seals the API key under the new row's AAD and inserts the row.
func (c *CredentialCore) create(ctx context.Context, logger *slog.Logger, scope, scopeID, createdBy string, in CredentialInput) (airepo.Credential, error) {
	provider, in, err := c.prepare(ctx, in)
	if err != nil {
		return airepo.Credential{}, err
	}
	if in.APIKey == "" {
		return airepo.Credential{}, invalid("api_key must not be empty")
	}
	if err := c.probe(ctx, provider, in.BaseURL, in.APIKey, in.FastModel, in.SmartModel); err != nil {
		return airepo.Credential{}, err
	}
	id := uuid.New().String()
	sealed, err := c.keys.Seal([]byte(in.APIKey), airepo.CredentialSecretAAD(scope, scopeID, id))
	if err != nil {
		logger.ErrorContext(ctx, "ai: seal api key failed", "error", err)
		return airepo.Credential{}, connect.NewError(connect.CodeInternal, "ai: create credential failed")
	}
	row, err := c.store.Create(ctx, airepo.NewCredential{
		ID: id, Scope: scope, ScopeID: scopeID, Provider: provider, BaseURL: in.BaseURL,
		Secret: sealed, FastModel: in.FastModel, SmartModel: in.SmartModel, CreatedBy: createdBy,
	})
	if err != nil {
		return airepo.Credential{}, storeError(ctx, logger, "create credential", err)
	}
	return c.recordSuccess(ctx, logger, row), nil
}

// update changes a credential's endpoint and models, and its key when
// in.APIKey is set. The provider cannot change: in.Provider is taken from the
// stored row. Changing base_url requires a new api_key, so the stored key is
// only ever sent to the endpoint it was verified against.
func (c *CredentialCore) update(ctx context.Context, logger *slog.Logger, cur airepo.Credential, in CredentialInput) (airepo.Credential, error) {
	in.Provider = providerProto(cur.Provider)
	_, in, err := c.prepare(ctx, in)
	if err != nil {
		return airepo.Credential{}, err
	}
	if in.APIKey == "" && in.BaseURL != cur.BaseURL {
		// The stored key was only verified against the current endpoint; it
		// must not be sent to a new one by a caller who cannot read it.
		return airepo.Credential{}, invalid("api_key is required when base_url changes")
	}
	changed := in.APIKey != "" || in.BaseURL != cur.BaseURL || in.FastModel != cur.FastModel || in.SmartModel != cur.SmartModel
	if changed {
		apiKey := in.APIKey
		if apiKey == "" {
			if apiKey, err = c.openKey(ctx, logger, cur); err != nil {
				return airepo.Credential{}, err
			}
		}
		if err := c.probe(ctx, cur.Provider, in.BaseURL, apiKey, in.FastModel, in.SmartModel); err != nil {
			return airepo.Credential{}, err
		}
	}
	upd := airepo.UpdateCredential{BaseURL: in.BaseURL, FastModel: in.FastModel, SmartModel: in.SmartModel}
	if in.APIKey != "" {
		sealed, err := c.keys.Seal([]byte(in.APIKey), airepo.CredentialSecretAAD(cur.Scope, cur.ScopeID, cur.ID))
		if err != nil {
			logger.ErrorContext(ctx, "ai: seal api key failed", "error", err)
			return airepo.Credential{}, connect.NewError(connect.CodeInternal, "ai: update credential failed")
		}
		upd.Secret = &sealed
	}
	row, err := c.store.Update(ctx, cur.ID, upd, cur)
	if err != nil {
		return airepo.Credential{}, storeError(ctx, logger, "update credential", err)
	}
	if changed {
		row = c.recordSuccess(ctx, logger, row)
	}
	return row, nil
}

// openKey decrypts the stored API key under the row's AAD.
func (c *CredentialCore) openKey(ctx context.Context, logger *slog.Logger, cur airepo.Credential) (string, error) {
	plain, err := c.keys.Open(cur.Secret, airepo.CredentialSecretAAD(cur.Scope, cur.ScopeID, cur.ID))
	if err != nil {
		logger.ErrorContext(ctx, "ai: open api key failed", "credential_id", cur.ID, "error", err)
		return "", connect.NewError(connect.CodeInternal, "ai: credential key cannot be read")
	}
	return string(plain), nil
}

// probeError runs a probe per distinct model and returns the first failure with
// the key redacted and the text truncated, or "" when all succeed.
func (c *CredentialCore) probeError(ctx context.Context, provider, baseURL, apiKey string, models ...string) string {
	ctx, cancel := context.WithTimeout(ctx, verifyTimeout)
	defer cancel()
	seen := map[string]bool{}
	for _, model := range models {
		if seen[model] {
			continue
		}
		seen[model] = true
		err := c.verifier.Verify(ctx, VerifyTarget{Provider: provider, BaseURL: baseURL, APIKey: apiKey, Model: model})
		if err != nil {
			return sanitizeError(err.Error(), apiKey)
		}
	}
	return ""
}

// probe is probeError as a request error: a credential that fails
// verification is rejected before it is saved.
func (c *CredentialCore) probe(ctx context.Context, provider, baseURL, apiKey string, models ...string) error {
	if msg := c.probeError(ctx, provider, baseURL, apiKey, models...); msg != "" {
		return connect.NewError(connect.CodeInvalidArgument, (&verificationFailure{msg: msg}).Error()).WithCause(&verificationFailure{msg: msg})
	}
	return nil
}

// recordSuccess stamps a just-verified row. A failure to record is logged and
// the unstamped row returned: the credential itself was saved correctly.
func (c *CredentialCore) recordSuccess(ctx context.Context, logger *slog.Logger, row airepo.Credential) airepo.Credential {
	at := c.now()
	updated, err := c.store.RecordVerification(ctx, row.ID, &at, "")
	if err != nil {
		logger.ErrorContext(ctx, "ai: record verification failed", "credential_id", row.ID, "error", err)
		return row
	}
	return updated
}

// verifyStored re-probes a stored credential and records the outcome. A
// provider failure is state (last_error), not an RPC error.
func (c *CredentialCore) verifyStored(ctx context.Context, logger *slog.Logger, cur airepo.Credential) (airepo.Credential, error) {
	apiKey, err := c.openKey(ctx, logger, cur)
	if err != nil {
		return airepo.Credential{}, err
	}
	var verifiedAt *time.Time
	msg := c.probeError(ctx, cur.Provider, cur.BaseURL, apiKey, cur.FastModel, cur.SmartModel)
	if msg == "" {
		at := c.now()
		verifiedAt = &at
	}
	row, err := c.store.RecordVerification(ctx, cur.ID, verifiedAt, msg)
	if err != nil {
		return airepo.Credential{}, storeError(ctx, logger, "record credential verification", err)
	}
	return row, nil
}

// sanitizeError removes the API key from a provider error and caps its length
// at a rune boundary.
func sanitizeError(msg, apiKey string) string {
	if apiKey != "" {
		msg = strings.ReplaceAll(msg, apiKey, redactedKey)
	}
	if len(msg) > maxLastErrorBytes {
		msg = msg[:maxLastErrorBytes]
		for !utf8.ValidString(msg) {
			msg = msg[:len(msg)-1]
		}
	}
	return msg
}

// updateInput resolves an UpdateAiCredential request against the stored row: a
// field the mask names takes its value from req.resource, every other field
// keeps the stored value. The returned APIKey is empty unless the mask names
// "api_key" (the stored key is never carried over: update seals only a new one).
// CredentialETag covers what UpdateAiCredential can change. updated_at is not
// used: SetEnabled and verification move it. The nonce stands for the key, which
// every seal replaces.
func CredentialETag(c airepo.Credential) string {
	return etag.FromContent(c.BaseURL, c.FastModel, c.SmartModel, c.Secret.Nonce)
}

func updateInput(cur airepo.Credential, req *aiv1.UpdateAiCredentialRequest) (CredentialInput, error) {
	resource := req.GetResource()
	if resource == nil {
		resource = &aiv1.AiCredential{}
	}
	paths, err := fieldmask.Resolve(resource, req.GetUpdateMask())
	if err != nil {
		return CredentialInput{}, invalid("%v", err)
	}
	if err := etag.Check(CredentialETag(cur), resource.GetEtag()); err != nil {
		if errors.Is(err, etag.ErrMismatch) {
			return CredentialInput{}, connecterr.Cause(connect.CodeAborted, fmt.Errorf("ai: %w", err))
		}
		return CredentialInput{}, invalid("%v", err)
	}
	in := CredentialInput{BaseURL: cur.BaseURL, FastModel: cur.FastModel, SmartModel: cur.SmartModel}
	for _, path := range paths {
		switch path {
		case "base_url":
			in.BaseURL = resource.GetBaseUrl()
		case "api_key":
			in.APIKey = resource.GetApiKey()
		case "fast_model":
			in.FastModel = resource.GetFastModel()
		case "smart_model":
			in.SmartModel = resource.GetSmartModel()
		default:
			return CredentialInput{}, invalid("only base_url, api_key, fast_model and smart_model can be updated, got %q", path)
		}
	}
	return in, nil
}
