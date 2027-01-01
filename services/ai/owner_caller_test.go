package ai_test

import (
	"context"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/connecttest"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// A ServiceAccount stored as an owner must not act as one: whoever can rotate its key would choose
// where the Organization's prompts are sent.
func TestCreate_Organization_AServiceAccountIsNotAnOwner(t *testing.T) {
	orgID := uuid.New().String()
	f := newFixture(t, nil, map[string]string{orgID + "/sa-1": "owner"})
	req := createProjectReq(orgID)
	req.Scope = aiv1.AiCredentialScope_AI_CREDENTIAL_SCOPE_ORGANIZATION
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "sa-1")

	_, err := f.srv.CreateAiCredential(connecttest.WithRequest(t, context.Background(), req))

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}
