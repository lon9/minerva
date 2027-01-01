package hydralogin_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

// audienceHydra is a recording double for the two Hydra Admin API calls
// AddClientAudience/RemoveClientAudience make: GET /admin/clients/{id} (read
// the current allow-list) and PATCH /admin/clients/{id} (replace it).
type audienceHydra struct {
	mu sync.Mutex

	getStatus   int
	getAudience []string
	patchStatus int

	requests   []string
	patchBodys [][]map[string]any
}

func (h *audienceHydra) start(t *testing.T) *hydralogin.HydraClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.requests = append(h.requests, r.Method+" "+r.URL.Path)
		switch r.Method {
		case http.MethodGet:
			w.WriteHeader(h.getStatus)
			_ = json.NewEncoder(w).Encode(map[string]any{"client_id": "sa-client", "audience": h.getAudience})
		case http.MethodPatch:
			raw, _ := io.ReadAll(r.Body)
			var body []map[string]any
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Errorf("decode patch body %q: %v", raw, err)
			}
			h.patchBodys = append(h.patchBodys, body)
			w.WriteHeader(h.patchStatus)
			_, _ = w.Write([]byte(`{}`))
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	}))
	t.Cleanup(srv.Close)
	return &hydralogin.HydraClient{AdminURL: srv.URL}
}

func (h *audienceHydra) patchedAudience(t *testing.T) []any {
	t.Helper()
	if len(h.patchBodys) != 1 {
		t.Fatalf("PATCH count = %d, want 1 (requests: %v)", len(h.patchBodys), h.requests)
	}
	body := h.patchBodys[0]
	if len(body) != 1 || body[0]["op"] != "replace" || body[0]["path"] != "/audience" {
		t.Fatalf("patch body = %v, want a single replace /audience op", body)
	}
	got, _ := body[0]["value"].([]any)
	return got
}

func TestAuditIngestAudience_isTheDedicatedIngestValue(t *testing.T) {
	// ADR-0050 Decision 5: writers verify this exact value, so it is part of
	// the wire contract between IAM Admin and cmd/audit-writer.
	if hydralogin.AuditIngestAudience != "minerva-audit-ingest" {
		t.Fatalf("AuditIngestAudience = %q, want minerva-audit-ingest", hydralogin.AuditIngestAudience)
	}
	if hydralogin.AuditIngestAudience == hydralogin.GatewayAudience {
		t.Fatalf("the ingest audience must differ from the gateway audience")
	}
}

func TestHydraClient_AddClientAudience_appendsToTheExistingAllowList(t *testing.T) {
	// Arrange
	h := &audienceHydra{getStatus: http.StatusOK, getAudience: []string{hydralogin.GatewayAudience}, patchStatus: http.StatusOK}
	c := h.start(t)

	// Act
	err := c.AddClientAudience(context.Background(), "sa-client", hydralogin.AuditIngestAudience)

	// Assert
	if err != nil {
		t.Fatalf("AddClientAudience: %v", err)
	}
	want := []any{hydralogin.GatewayAudience, hydralogin.AuditIngestAudience}
	if got := h.patchedAudience(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("patched audience = %v, want %v", got, want)
	}
	if h.requests[0] != "GET /admin/clients/sa-client" || h.requests[1] != "PATCH /admin/clients/sa-client" {
		t.Fatalf("requests = %v, want GET then PATCH on the client", h.requests)
	}
}

func TestHydraClient_AddClientAudience_isANoOpWhenAlreadyAllowed(t *testing.T) {
	// Arrange: re-registering an already-registered service (the upgrade
	// procedure for existing trusted services) must not rewrite the client.
	h := &audienceHydra{getStatus: http.StatusOK, getAudience: []string{hydralogin.GatewayAudience, hydralogin.AuditIngestAudience}, patchStatus: http.StatusOK}
	c := h.start(t)

	// Act
	err := c.AddClientAudience(context.Background(), "sa-client", hydralogin.AuditIngestAudience)

	// Assert
	if err != nil {
		t.Fatalf("AddClientAudience: %v", err)
	}
	if len(h.patchBodys) != 0 {
		t.Fatalf("PATCH sent for an already-allowed audience: %v", h.patchBodys)
	}
}

func TestHydraClient_AddClientAudience_failsWhenTheClientDoesNotExist(t *testing.T) {
	// Arrange
	h := &audienceHydra{getStatus: http.StatusNotFound}
	c := h.start(t)

	// Act
	err := c.AddClientAudience(context.Background(), "gone", hydralogin.AuditIngestAudience)

	// Assert
	if err == nil {
		t.Fatalf("AddClientAudience returned nil for a missing client")
	}
	if len(h.patchBodys) != 0 {
		t.Fatalf("PATCH sent for a missing client")
	}
}

func TestHydraClient_AddClientAudience_surfacesHydraFailures(t *testing.T) {
	tests := []struct {
		name        string
		getStatus   int
		patchStatus int
	}{
		{name: "read fails", getStatus: http.StatusInternalServerError, patchStatus: http.StatusOK},
		{name: "write fails", getStatus: http.StatusOK, patchStatus: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			h := &audienceHydra{getStatus: tt.getStatus, getAudience: []string{hydralogin.GatewayAudience}, patchStatus: tt.patchStatus}
			c := h.start(t)

			// Act
			err := c.AddClientAudience(context.Background(), "sa-client", hydralogin.AuditIngestAudience)

			// Assert
			if err == nil {
				t.Fatalf("AddClientAudience returned nil, want an error")
			}
		})
	}
}

func TestHydraClient_RemoveClientAudience_dropsOnlyThatAudience(t *testing.T) {
	// Arrange
	h := &audienceHydra{getStatus: http.StatusOK, getAudience: []string{hydralogin.GatewayAudience, hydralogin.AuditIngestAudience}, patchStatus: http.StatusOK}
	c := h.start(t)

	// Act
	err := c.RemoveClientAudience(context.Background(), "sa-client", hydralogin.AuditIngestAudience)

	// Assert
	if err != nil {
		t.Fatalf("RemoveClientAudience: %v", err)
	}
	want := []any{hydralogin.GatewayAudience}
	if got := h.patchedAudience(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("patched audience = %v, want %v", got, want)
	}
}

func TestHydraClient_RemoveClientAudience_sendsAnEmptyListNotNull(t *testing.T) {
	// Arrange: a JSON null would be rejected or stored as "no allow-list".
	h := &audienceHydra{getStatus: http.StatusOK, getAudience: []string{hydralogin.AuditIngestAudience}, patchStatus: http.StatusOK}
	c := h.start(t)

	// Act
	err := c.RemoveClientAudience(context.Background(), "sa-client", hydralogin.AuditIngestAudience)

	// Assert
	if err != nil {
		t.Fatalf("RemoveClientAudience: %v", err)
	}
	if got := h.patchedAudience(t); got == nil || len(got) != 0 {
		t.Fatalf("patched audience = %#v, want an empty (non-nil) list", got)
	}
}

func TestHydraClient_RemoveClientAudience_isANoOpWhenNotAllowed(t *testing.T) {
	// Arrange
	h := &audienceHydra{getStatus: http.StatusOK, getAudience: []string{hydralogin.GatewayAudience}, patchStatus: http.StatusOK}
	c := h.start(t)

	// Act
	err := c.RemoveClientAudience(context.Background(), "sa-client", hydralogin.AuditIngestAudience)

	// Assert
	if err != nil {
		t.Fatalf("RemoveClientAudience: %v", err)
	}
	if len(h.patchBodys) != 0 {
		t.Fatalf("PATCH sent although the audience was never allowed: %v", h.patchBodys)
	}
}

func TestHydraClient_RemoveClientAudience_treatsAMissingClientAsAlreadyRemoved(t *testing.T) {
	// Arrange: a deleted client can no longer obtain any token, so revoking
	// its audience has nothing left to do (and Revoke must stay idempotent).
	h := &audienceHydra{getStatus: http.StatusNotFound}
	c := h.start(t)

	// Act
	err := c.RemoveClientAudience(context.Background(), "gone", hydralogin.AuditIngestAudience)

	// Assert
	if err != nil {
		t.Fatalf("RemoveClientAudience returned %v for a missing client, want nil", err)
	}
}

func TestHydraClient_RemoveClientAudience_surfacesHydraFailures(t *testing.T) {
	tests := []struct {
		name        string
		getStatus   int
		patchStatus int
	}{
		{name: "read fails", getStatus: http.StatusInternalServerError, patchStatus: http.StatusOK},
		{name: "write fails", getStatus: http.StatusOK, patchStatus: http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			h := &audienceHydra{getStatus: tt.getStatus, getAudience: []string{hydralogin.AuditIngestAudience}, patchStatus: tt.patchStatus}
			c := h.start(t)

			// Act
			err := c.RemoveClientAudience(context.Background(), "sa-client", hydralogin.AuditIngestAudience)

			// Assert
			if err == nil {
				t.Fatalf("RemoveClientAudience returned nil, want an error")
			}
		})
	}
}

func TestHydraClient_AddClientAudience_treatsAnAbsentOrNullAllowListAsEmpty(t *testing.T) {
	for _, tt := range []struct {
		name string
		body string
	}{
		{name: "absent", body: `{"client_id":"sa-client"}`},
		{name: "null", body: `{"client_id":"sa-client","audience":null}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			var patched []map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					_, _ = w.Write([]byte(tt.body))
					return
				}
				if err := json.NewDecoder(r.Body).Decode(&patched); err != nil {
					t.Errorf("decode patch body: %v", err)
				}
				_, _ = w.Write([]byte(`{}`))
			}))
			t.Cleanup(srv.Close)
			c := &hydralogin.HydraClient{AdminURL: srv.URL}

			// Act
			err := c.AddClientAudience(context.Background(), "sa-client", hydralogin.AuditIngestAudience)

			// Assert
			if err != nil {
				t.Fatalf("AddClientAudience: %v", err)
			}
			want := []any{hydralogin.AuditIngestAudience}
			if len(patched) != 1 || !reflect.DeepEqual(patched[0]["value"], want) {
				t.Fatalf("patch = %v, want a single replace to %v", patched, want)
			}
		})
	}
}

func TestHydraClient_RemoveClientAudience_dropsEveryDuplicateCopy(t *testing.T) {
	// Arrange
	h := &audienceHydra{getStatus: http.StatusOK, getAudience: []string{hydralogin.AuditIngestAudience, hydralogin.GatewayAudience, hydralogin.AuditIngestAudience}, patchStatus: http.StatusOK}
	c := h.start(t)

	// Act
	err := c.RemoveClientAudience(context.Background(), "sa-client", hydralogin.AuditIngestAudience)

	// Assert
	if err != nil {
		t.Fatalf("RemoveClientAudience: %v", err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if want := []any{hydralogin.GatewayAudience}; !reflect.DeepEqual(h.patchedAudience(t), want) {
		t.Fatalf("patched audience = %v, want %v", h.patchedAudience(t), want)
	}
}
