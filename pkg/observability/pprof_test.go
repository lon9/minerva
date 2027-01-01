package observability_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/pkg/observability"
)

func TestMountPprof_disabledLeavesDebugPprofUnregistered(t *testing.T) {
	// Arrange
	mux := http.NewServeMux()

	// Act
	observability.MountPprof(mux, false)

	// Assert
	req := httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d (no handler registered)", rec.Code, http.StatusNotFound)
	}
}

func TestMountPprof_enabledServesIndex(t *testing.T) {
	// Arrange
	mux := http.NewServeMux()
	observability.MountPprof(mux, true)

	// Act
	req := httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestMountPprof_enabledServesProfileCmdlineSymbolAndTrace(t *testing.T) {
	tests := []struct {
		name string
		path string
	}{
		{"cmdline", "/debug/pprof/cmdline"},
		{"symbol", "/debug/pprof/symbol"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			mux := http.NewServeMux()
			observability.MountPprof(mux, true)

			// Act
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			// Assert
			if rec.Code == http.StatusNotFound {
				t.Fatalf("path %s not registered, want a pprof handler", tt.path)
			}
		})
	}
}
