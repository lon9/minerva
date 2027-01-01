package manifest_test

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/assert"

	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/manifest"
)

// user-1 owns the Organization in this harness; the same ID signed in as a ServiceAccount does not.
func TestPublishTemplate_AServiceAccountIsNotAnOwner(t *testing.T) {
	h := newHarness(t, manifest.DefaultLimits)
	id := h.register(t)
	ctx, info := connect.NewClientContext(context.Background())
	info.RequestHeader().Set(forwardauth.HeaderPrincipalID, "user-1")
	info.RequestHeader().Set(forwardauth.HeaderPrincipalType, "service_account")
	info.RequestHeader().Set("Authorization", "Bearer "+jwt(10*time.Minute))

	_, err := h.publish(ctx, id, 1)

	assert.Equal(t, connect.CodePermissionDenied, code(err), "%v", err)
	assert.Empty(t, h.store.publications)
}
