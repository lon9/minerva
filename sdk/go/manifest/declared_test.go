package manifest

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
)

func TestParse_RecordsDeclaredPathsIncludingZeroValues(t *testing.T) {
	// Arrange
	src := `
apiVersion: minerva.dev/v1
kind: Database
metadata:
  name: orders
  project: shop
  environment: prod
spec:
  highAvailability: false
  plan: DATABASE_PLAN_SMALL
---
apiVersion: minerva.dev/v1
kind: Application
metadata:
  name: web
  project: shop
  environment: prod
spec:
  scaling:
    min_replicas: 0
    maxReplicas: 3
  displayName: ""
`

	// Act
	got, err := Parse(strings.NewReader(src))

	// Assert
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.True(t, got[0].Declared["high_availability"], "an explicit false is declared")
	assert.True(t, got[0].Declared["plan"])
	assert.True(t, got[1].Declared["scaling.min_replicas"], "snake_case and camelCase both resolve to the proto name")
	assert.True(t, got[1].Declared["scaling.max_replicas"])
	assert.True(t, got[1].Declared["display_name"], "an explicit empty string is declared")
	assert.False(t, got[0].Declared["engine"], "an omitted field is not declared")
}

func TestCompareDeclared_ResetsADeclaredZeroValue(t *testing.T) {
	desired := &databasev1.CreateDatabaseRequest{Name: "orders"} // high_availability: false
	actual := &databasev1.Database{Name: "orders", HighAvailability: true}

	t.Run("an undeclared zero is left alone", func(t *testing.T) {
		got, err := CompareDeclared(desired, actual, nil)

		require.NoError(t, err)
		assert.Equal(t, ActionNone, got.Action)
	})

	t.Run("a declared zero is sent as an update", func(t *testing.T) {
		got, err := CompareDeclared(desired, actual, map[string]bool{"high_availability": true})

		require.NoError(t, err)
		assert.Equal(t, ActionUpdate, got.Action)
		assert.Equal(t, []string{"high_availability"}, got.Paths)
	})

	t.Run("a declared zero equal to the live value is no change", func(t *testing.T) {
		got, err := CompareDeclared(desired, &databasev1.Database{Name: "orders"}, map[string]bool{"high_availability": true})

		require.NoError(t, err)
		assert.Equal(t, ActionNone, got.Action)
	})

	t.Run("a declared nested zero resets only that leaf", func(t *testing.T) {
		d := &applicationv1.CreateApplicationRequest{Name: "web", Scaling: &applicationv1.ScalingPolicy{MaxReplicas: 3}}
		a := &applicationv1.Application{Name: "web", Scaling: &applicationv1.ScalingPolicy{MinReplicas: 2, MaxReplicas: 3}}

		got, err := CompareDeclared(d, a, map[string]bool{"scaling.min_replicas": true, "scaling.max_replicas": true})

		require.NoError(t, err)
		assert.Equal(t, []string{"scaling.min_replicas"}, got.Paths)
	})
}

func TestBuildPlan_ResetsAFieldDeclaredAsFalse(t *testing.T) {
	// Arrange
	res := envScoped(resolved(KindDatabase, "orders", &databasev1.CreateDatabaseRequest{Name: "orders"}, nil))
	res.Declared = map[string]bool{"high_availability": true}
	f := &fakeFinder{live: map[string]proto.Message{
		"Database/orders": &databasev1.Database{DatabaseId: "d1", Name: "orders", HighAvailability: true},
	}}

	// Act
	plan, err := BuildPlan(context.Background(), f, []Resolved{res}, Marking{})

	// Assert
	require.NoError(t, err)
	assert.Equal(t, ActionUpdate, plan.Entries[0].Change.Action)
	assert.Equal(t, []string{"high_availability"}, plan.Entries[0].Change.Paths)
}

func TestUpdateRequest_SendsADeclaredZeroValueInTheMask(t *testing.T) {
	// Arrange
	res := named(KindDatabase, "orders", Resolved{
		Spec:      &databasev1.CreateDatabaseRequest{Name: "orders"},
		ProjectID: "p1", EnvironmentID: "e1",
	})
	live := &databasev1.Database{DatabaseId: "d1", Name: "orders", HighAvailability: true, Etag: "rv1"}

	// Act
	got, err := UpdateRequest(res, live, Change{Action: ActionUpdate, Paths: []string{"high_availability"}})

	// Assert
	require.NoError(t, err)
	req := got.(*databasev1.UpdateDatabaseRequest)
	assert.False(t, req.Resource.HighAvailability)
	assert.Equal(t, []string{"high_availability"}, req.UpdateMask.Paths)
}
