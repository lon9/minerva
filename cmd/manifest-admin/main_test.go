package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/connecttest"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

func TestPublicMuxDoesNotRouteServiceOperator(t *testing.T) {
	mux := newHTTPMux(connecttest.ProbeServer("/paas.manifest.v1.ManifestService/Probe"))
	rec := httptest.NewRecorder()

	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/paas.serviceoperator.v1.ServiceOperatorService/DescribeCatalog", nil))

	require.Equal(t, http.StatusNotFound, rec.Code)
}

type fakeEnablement struct{ available, enabled []string }

func (f fakeEnablement) ListAvailableServices(context.Context, string) ([]*projectv1.AvailableService, error) {
	var out []*projectv1.AvailableService
	for _, n := range f.available {
		out = append(out, &projectv1.AvailableService{ServiceName: n})
	}
	return out, nil
}

func (f fakeEnablement) ListEnabledServices(context.Context, string) ([]*projectv1.EnabledService, error) {
	var out []*projectv1.EnabledService
	for _, n := range f.enabled {
		out = append(out, &projectv1.EnabledService{ServiceName: n})
	}
	return out, nil
}

func TestDisabledServices(t *testing.T) {
	states := serviceStates{fakeEnablement{available: []string{"database", "kv", "pubsub"}, enabled: []string{"kv"}}}

	got, err := states.DisabledServices(context.Background(), "p1", []string{"application", "database", "kv", "pubsub"})

	require.NoError(t, err)
	// application is not something the Project can enable, so it is always on.
	assert.Equal(t, []string{"database", "pubsub"}, got)
}
