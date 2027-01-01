package devcluster

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/services/application"
)

// The slug check in CreateApplication is a List followed by a Create, so two
// concurrent requests can both pass it. Against a real apiserver (where the
// fake client's serialisation does not hide the window) exactly one of them
// must win and the rest must see ErrNameTaken.
func TestCreateApplication_ConcurrentSameNameYieldsExactlyOneApplication(t *testing.T) {
	c := connectCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// Arrange
	projectID, environmentID := c.environmentIDs(ctx, t)
	dir := staticDirectory{info: envensure.Info{ID: environmentID, ProjectID: projectID, Name: "Production"}}
	svc := application.NewService(c.ctrl, dir)
	const racers = 8

	// Act
	errs := make([]error, racers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range racers {
		wg.Go(func() {
			<-start
			_, errs[i] = svc.CreateApplication(ctx, application.CreateInput{
				ProjectID: projectID, EnvironmentID: environmentID, DisplayName: "racer", Kind: paasv1beta1.ApplicationKindWeb, Name: "race",
			})
		})
	}
	close(start)
	wg.Wait()

	// Assert
	var apps paasv1beta1.ApplicationList
	require.NoError(t, c.ctrl.List(ctx, &apps, client.InNamespace(paasv1beta1.NamespaceName(environmentID))))
	created, taken := 0, 0
	for _, err := range errs {
		switch err {
		case nil:
			created++
		case application.ErrNameTaken:
			taken++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	require.Equal(t, 1, created, "callers that saw success")
	require.Equal(t, racers-1, taken, "callers that saw ErrNameTaken")
	require.Len(t, apps.Items, 1, "Applications persisted with the same name")
}
