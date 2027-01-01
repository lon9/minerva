package ai

import (
	"context"
	"errors"
	"io"
	"iter"

	"google.golang.org/protobuf/types/known/fieldmaskpb"

	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
)

// CreateCredentialInput holds CreateAiCredential's inputs. Scope is
// ORGANIZATION or PROJECT; the OPERATOR scope has its own service.
type CreateCredentialInput struct {
	Scope      aiv1.AiCredentialScope
	ScopeID    string
	Provider   aiv1.AiProvider
	BaseURL    string
	APIKey     string
	FastModel  string
	SmartModel string
}

// UpdateCredentialInput holds UpdateAiCredential's inputs. An empty APIKey
// keeps the stored key.
type UpdateCredentialInput struct {
	ID         string
	BaseURL    string
	APIKey     string
	FastModel  string
	SmartModel string
	// ETag is the one read from the credential; a stale one fails with Aborted.
	ETag string
}

// CreateCredential stores a credential after the server verifies it against
// the provider; a failed verification stores nothing.
func (c *Client) CreateCredential(ctx context.Context, in CreateCredentialInput) (*aiv1.AiCredential, error) {
	return c.svc.CreateAiCredential(ctx, &aiv1.CreateAiCredentialRequest{
		Scope:      in.Scope,
		ScopeId:    in.ScopeID,
		Provider:   in.Provider,
		BaseUrl:    in.BaseURL,
		ApiKey:     in.APIKey,
		FastModel:  in.FastModel,
		SmartModel: in.SmartModel,
	})
}

// UpdateCredential changes a credential; the server re-verifies when the key,
// base URL or models change.
func (c *Client) UpdateCredential(ctx context.Context, in UpdateCredentialInput) (*aiv1.AiCredential, error) {
	resource := &aiv1.AiCredential{BaseUrl: in.BaseURL, FastModel: in.FastModel, SmartModel: in.SmartModel, Etag: in.ETag}
	paths := []string{"base_url", "fast_model", "smart_model"}
	if in.APIKey != "" {
		resource.ApiKey = in.APIKey
		paths = append(paths, "api_key")
	}
	return c.svc.UpdateAiCredential(ctx, &aiv1.UpdateAiCredentialRequest{
		AiCredentialId: in.ID,
		Resource:       resource,
		UpdateMask:     &fieldmaskpb.FieldMask{Paths: paths},
	})
}

// DeleteCredential removes a credential and its encrypted key.
func (c *Client) DeleteCredential(ctx context.Context, id string) error {
	_, err := c.svc.DeleteAiCredential(ctx, &aiv1.DeleteAiCredentialRequest{AiCredentialId: id})
	return err
}

// SetCredentialEnabled stops or resumes a credential without deleting it.
func (c *Client) SetCredentialEnabled(ctx context.Context, id string, enabled bool) (*aiv1.AiCredential, error) {
	return c.svc.SetAiCredentialEnabled(ctx, &aiv1.SetAiCredentialEnabledRequest{AiCredentialId: id, Enabled: enabled})
}

// GetCredential returns one credential (never its key).
func (c *Client) GetCredential(ctx context.Context, id string) (*aiv1.AiCredential, error) {
	return c.svc.GetAiCredential(ctx, &aiv1.GetAiCredentialRequest{AiCredentialId: id})
}

// ListCredentials returns the credential of an ORGANIZATION or PROJECT scope
// (zero or one entry, as a scope holds at most one).
func (c *Client) ListCredentials(ctx context.Context, scope aiv1.AiCredentialScope, scopeID string) ([]*aiv1.AiCredential, error) {
	resp, err := c.svc.ListAiCredentials(ctx, &aiv1.ListAiCredentialsRequest{Scope: scope, ScopeId: scopeID})
	if err != nil {
		return nil, err
	}
	return resp.Credentials, nil
}

// VerifyCredential re-runs the provider check on a stored credential. A
// provider-side failure is reported in the returned credential's LastError,
// not as an error.
func (c *Client) VerifyCredential(ctx context.Context, id string) (*aiv1.AiCredential, error) {
	return c.svc.VerifyAiCredential(ctx, &aiv1.VerifyAiCredentialRequest{AiCredentialId: id})
}

// GetEffectiveCredential reports which credential a Project resolves to
// (PROJECT, else ORGANIZATION); Available=false means AI features are off.
func (c *Client) GetEffectiveCredential(ctx context.Context, projectID string) (*aiv1.GetEffectiveAiCredentialResponse, error) {
	return c.svc.GetEffectiveAiCredential(ctx, &aiv1.GetEffectiveAiCredentialRequest{ProjectId: projectID})
}

// GetUsage returns the Project's token usage per UTC day and feature over the
// last days days (0 means the server default of 30; the maximum is 90).
func (c *Client) GetUsage(ctx context.Context, projectID string, days int32) (*aiv1.GetAiUsageResponse, error) {
	return c.svc.GetAiUsage(ctx, &aiv1.GetAiUsageRequest{ProjectId: projectID, Days: days})
}

// FailureTarget is what AnalyzeFailure investigates: exactly one of a Build,
// a Release or an Application. Build it with BuildTarget, ReleaseTarget or
// ApplicationTarget; the zero value is rejected.
type FailureTarget struct {
	buildID, releaseID, applicationID string
}

// BuildTarget targets a Build.
func BuildTarget(id string) FailureTarget { return FailureTarget{buildID: id} }

// ReleaseTarget targets a Release.
func ReleaseTarget(id string) FailureTarget { return FailureTarget{releaseID: id} }

// ApplicationTarget targets an Application.
func ApplicationTarget(id string) FailureTarget { return FailureTarget{applicationID: id} }

var errNoTarget = errors.New("ai: a failure target (build, release or application) is required")

// AnalyzeFailure asks the AI service to investigate a failed deployment with
// read-only tools and waits for its structured diagnosis, which can take
// minutes. It runs with the caller's own permissions.
func (c *Client) AnalyzeFailure(ctx context.Context, projectID, environmentID string, target FailureTarget) (*aiv1.AnalyzeFailureResult, error) {
	req := &aiv1.AnalyzeFailureRequest{ProjectId: projectID, EnvironmentId: environmentID}
	switch {
	case target.buildID != "":
		req.Target = &aiv1.AnalyzeFailureRequest_BuildId{BuildId: target.buildID}
	case target.releaseID != "":
		req.Target = &aiv1.AnalyzeFailureRequest_ReleaseId{ReleaseId: target.releaseID}
	case target.applicationID != "":
		req.Target = &aiv1.AnalyzeFailureRequest_ApplicationId{ApplicationId: target.applicationID}
	default:
		return nil, errNoTarget
	}
	started, err := c.svc.AnalyzeFailure(ctx, req)
	if err != nil {
		return nil, err
	}
	run, err := c.wait(ctx, projectID, started)
	if err != nil {
		return nil, err
	}
	return run.GetAnalysis(), nil
}

// Chat opens a Chat server-stream and lazily yields each ChatEvent: tool
// calls and results (names and success only), then one final Done. The server
// keeps no history, so messages is the whole conversation, oldest first, and
// must end with a USER message. Like AnalyzeFailure it runs with the caller's
// own permissions. Breaking out of the loop or cancelling ctx stops the run.
func (c *Client) Chat(ctx context.Context, projectID string, messages []*aiv1.ChatMessage) iter.Seq2[*aiv1.ChatEvent, error] {
	return func(yield func(*aiv1.ChatEvent, error) bool) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		stream, err := c.svc.Chat(ctx, &aiv1.ChatRequest{ProjectId: projectID, Messages: messages})
		if err != nil {
			yield(nil, err)
			return
		}
		for {
			ev, err := stream.Recv()
			if err == io.EOF {
				return
			}
			if err != nil {
				yield(nil, err)
				return
			}
			if !yield(ev, nil) {
				return
			}
		}
	}
}

// DesignArchitecture asks the AI service to turn natural-language requirements
// into a manifest for `minerva apply`. It runs with the caller's own
// permissions and never applies anything: the response's ManifestYaml is
// re-validated by the server, and Valid reports whether it passed. An empty
// environmentID lets the design pick one.
func (c *Client) DesignArchitecture(ctx context.Context, projectID, environmentID, requirements string) (*aiv1.DesignArchitectureResult, error) {
	started, err := c.svc.DesignArchitecture(ctx, &aiv1.DesignArchitectureRequest{
		ProjectId:     projectID,
		EnvironmentId: environmentID,
		Requirements:  requirements,
	})
	if err != nil {
		return nil, err
	}
	run, err := c.wait(ctx, projectID, started)
	if err != nil {
		return nil, err
	}
	return run.GetDesign(), nil
}
