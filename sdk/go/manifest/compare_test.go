package manifest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

func TestCompare(t *testing.T) {
	scaling := func(lo, hi int32) *applicationv1.ScalingPolicy {
		return &applicationv1.ScalingPolicy{MinReplicas: lo, MaxReplicas: hi}
	}
	web := applicationv1.ApplicationKind_APPLICATION_KIND_WEB
	worker := applicationv1.ApplicationKind_APPLICATION_KIND_WORKER

	tests := []struct {
		name          string
		desired       *applicationv1.CreateApplicationRequest
		actual        proto.Message // nil: the resource does not exist
		wantAction    Action
		wantPaths     []string
		wantImmutable []string
	}{
		{
			name:       "creates when the resource does not exist",
			desired:    &applicationv1.CreateApplicationRequest{Name: "web"},
			wantAction: ActionCreate,
		},
		{
			name:       "reports no change when every declared field matches",
			desired:    &applicationv1.CreateApplicationRequest{Name: "web", DisplayName: "Web", Scaling: scaling(1, 3)},
			actual:     &applicationv1.Application{Name: "web", DisplayName: "Web", Scaling: scaling(1, 3), Hostname: "web.example.test", ReadyReplicas: 2},
			wantAction: ActionNone,
		},
		{
			name:       "ignores fields the manifest does not declare",
			desired:    &applicationv1.CreateApplicationRequest{Name: "web"},
			actual:     &applicationv1.Application{Name: "web", DisplayName: "Edited in console", Scaling: scaling(2, 9)},
			wantAction: ActionNone,
		},
		{
			name:       "updates a differing scalar",
			desired:    &applicationv1.CreateApplicationRequest{Name: "web", DisplayName: "New"},
			actual:     &applicationv1.Application{Name: "web", DisplayName: "Old"},
			wantAction: ActionUpdate,
			wantPaths:  []string{"display_name"},
		},
		{
			name:       "narrows a nested message to the differing leaf",
			desired:    &applicationv1.CreateApplicationRequest{Name: "web", Scaling: scaling(1, 5)},
			actual:     &applicationv1.Application{Name: "web", Scaling: scaling(1, 3)},
			wantAction: ActionUpdate,
			wantPaths:  []string{"scaling.max_replicas"},
		},
		{
			name:       "updates a nested message that is unset on the resource",
			desired:    &applicationv1.CreateApplicationRequest{Name: "web", Scaling: scaling(1, 3)},
			actual:     &applicationv1.Application{Name: "web"},
			wantAction: ActionUpdate,
			wantPaths:  []string{"scaling.min_replicas", "scaling.max_replicas"},
		},
		{
			name:          "replaces when an immutable field differs",
			desired:       &applicationv1.CreateApplicationRequest{Name: "web", Kind: worker},
			actual:        &applicationv1.Application{Name: "web", Kind: web},
			wantAction:    ActionReplace,
			wantImmutable: []string{"kind"},
		},
		{
			name:          "keeps mutable differences next to a replacement",
			desired:       &applicationv1.CreateApplicationRequest{Name: "web", DisplayName: "New", Kind: worker},
			actual:        &applicationv1.Application{Name: "web", DisplayName: "Old", Kind: web},
			wantAction:    ActionReplace,
			wantPaths:     []string{"display_name"},
			wantImmutable: []string{"kind"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			got, err := Compare(tc.desired, tc.actual)

			// Assert
			require.NoError(t, err)
			assert.Equal(t, tc.wantAction, got.Action)
			assert.Equal(t, tc.wantPaths, got.Paths)
			assert.Equal(t, tc.wantImmutable, got.Immutable)
		})
	}
}

// A second application of the same declaration must find nothing to do
// (ADR-0130 idempotence), even though the resource carries server-set fields.
func TestCompare_IsIdempotentAfterApplyingTheDeclaration(t *testing.T) {
	// Arrange
	desired := &applicationv1.CreateApplicationRequest{Name: "web", DisplayName: "Web", Scaling: &applicationv1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 3}}
	stored := &applicationv1.Application{Name: "web", DisplayName: "Old", ApplicationId: "app-1", Etag: "7"}

	// Act
	first, err := Compare(desired, stored)
	require.NoError(t, err)
	stored.DisplayName = desired.GetDisplayName()
	stored.Scaling = proto.Clone(desired.GetScaling()).(*applicationv1.ScalingPolicy)
	second, err := Compare(desired, stored)

	// Assert
	require.NoError(t, err)
	assert.Equal(t, ActionUpdate, first.Action)
	assert.Equal(t, ActionNone, second.Action)
}
