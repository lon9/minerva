package hydralogin_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

// A dynamically registered client is always a public MCP client: the server, not
// the caller, decides the audience, grants and scope (ADR-0165).
func TestHydraClient_CreateMCPClient_createsAPublicClientForTheMCPAudienceOnly(t *testing.T) {
	// Arrange
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/admin/clients" {
			t.Errorf("request = %s %s, want POST /admin/clients", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	spec := hydralogin.MCPClientSpec{ID: "id-1", Name: "Agent A", RedirectURIs: []string{"http://127.0.0.1/cb"}}

	// Act
	err := (&hydralogin.HydraClient{AdminURL: srv.URL}).CreateMCPClient(context.Background(), spec)

	// Assert
	if err != nil {
		t.Fatalf("CreateMCPClient: %v", err)
	}
	if body["client_id"] != "id-1" {
		t.Errorf("client_id = %v, want the given id", body["client_id"])
	}
	checks := map[string]any{
		"token_endpoint_auth_method": "none",
		"audience":                   []any{"minerva-mcp"},
		"grant_types":                []any{"authorization_code", "refresh_token"},
		"response_types":             []any{"code"},
		"scope":                      "openid offline_access offline mcp:read mcp:write",
		"client_name":                "Agent A",
	}
	for k, want := range checks {
		if !reflect.DeepEqual(body[k], want) {
			t.Errorf("%s = %v, want %v", k, body[k], want)
		}
	}
}
