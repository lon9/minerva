package main

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"
)

func TestRunRefusesToStartWithoutAUsableKey(t *testing.T) {
	t.Setenv("SECRET_ADMIN_DATABASE_URL", "postgres://x")
	t.Setenv("SECRET_ADMIN_SECRET_ENCRYPTION_KEY_REF", "k1=env:SECRET_ADMIN_MISSING_KEY")

	err := run(t.Context(), slog.New(slog.DiscardHandler))

	require.ErrorContains(t, err, "load secret encryption keys")
}

func TestPublicMuxDoesNotRouteServiceOperator(t *testing.T) {
	mux := newHTTPMux(connecttest.ProbeServer("/paas.secret.v1.SecretService/Probe"))
	rec := httptest.NewRecorder()

	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/paas.serviceoperator.v1.ServiceOperatorService/DescribeCatalog", nil))

	require.Equal(t, http.StatusNotFound, rec.Code)
}
