package hydralogin_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

type fakeMCPClients struct {
	got hydralogin.MCPClientSpec
	n   int
	err error
	// calls records the order of what was written, shared with fakeMCPRecords.
	calls *[]string
}

func (f *fakeMCPClients) CreateMCPClient(_ context.Context, spec hydralogin.MCPClientSpec) error {
	f.got = spec
	f.n++
	if f.calls != nil {
		*f.calls = append(*f.calls, "hydra "+spec.ID)
	}
	return f.err
}

type fakeMCPRecords struct {
	created [][2]string
	err     error
	calls   *[]string
}

func (f *fakeMCPRecords) Create(_ context.Context, clientID, name string) error {
	f.created = append(f.created, [2]string{clientID, name})
	if f.calls != nil {
		*f.calls = append(*f.calls, "record "+clientID)
	}
	return f.err
}

func register(t *testing.T, h *hydralogin.RegisterHandler, contentType, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/iam/register", strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRegisterHandler_rejectsRegistrationsOutsideTheAllowedShape(t *testing.T) {
	tests := []struct {
		name, body, wantError string
	}{
		{"no redirect uri", `{}`, "invalid_redirect_uri"},
		{"remote http redirect", `{"redirect_uris":["http://evil.example/cb"]}`, "invalid_redirect_uri"},
		{"https host not allowed", `{"redirect_uris":["https://evil.example/cb"]}`, "invalid_redirect_uri"},
		{"javascript scheme", `{"redirect_uris":["javascript:alert(1)"]}`, "invalid_redirect_uri"},
		{"fragment", `{"redirect_uris":["http://127.0.0.1/cb#x"]}`, "invalid_redirect_uri"},
		{"user info", `{"redirect_uris":["http://user@127.0.0.1/cb"]}`, "invalid_redirect_uri"},
		{"too many redirects", `{"redirect_uris":["http://127.0.0.1/1","http://127.0.0.1/2","http://127.0.0.1/3","http://127.0.0.1/4","http://127.0.0.1/5","http://127.0.0.1/6"]}`, "invalid_redirect_uri"},
		{"confidential client", `{"redirect_uris":["http://127.0.0.1/cb"],"token_endpoint_auth_method":"client_secret_basic"}`, "invalid_client_metadata"},
		{"device grant only", `{"redirect_uris":["http://127.0.0.1/cb"],"grant_types":["urn:ietf:params:oauth:grant-type:device_code"]}`, "invalid_client_metadata"},
		{"client credentials grant", `{"redirect_uris":["http://127.0.0.1/cb"],"grant_types":["client_credentials"]}`, "invalid_client_metadata"},
		{"implicit response type", `{"redirect_uris":["http://127.0.0.1/cb"],"response_types":["token"]}`, "invalid_client_metadata"},
		{"admin scope", `{"redirect_uris":["http://127.0.0.1/cb"],"scope":"iam.admin"}`, "invalid_client_metadata"},
		{"gateway audience", `{"redirect_uris":["http://127.0.0.1/cb"],"audience":["minerva-gateway"]}`, "invalid_client_metadata"},
		{"the CLI's own name", `{"redirect_uris":["http://127.0.0.1/cb"],"client_name":"Minerva  cli"}`, "invalid_client_metadata"},
		{"name too long", `{"redirect_uris":["http://127.0.0.1/cb"],"client_name":"` + strings.Repeat("a", 129) + `"}`, "invalid_client_metadata"},
		{"name with control character", `{"redirect_uris":["http://127.0.0.1/cb"],"client_name":"a\nb"}`, "invalid_client_metadata"},
		{"not json", `nope`, "invalid_client_metadata"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			clients := &fakeMCPClients{}
			h := &hydralogin.RegisterHandler{Clients: clients, Records: &fakeMCPRecords{}}

			// Act
			rec := register(t, h, "application/json", tt.body)

			// Assert
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body %s", rec.Code, rec.Body)
			}
			var resp struct{ Error string }
			_ = json.Unmarshal(rec.Body.Bytes(), &resp)
			if resp.Error != tt.wantError {
				t.Errorf("error = %q, want %q", resp.Error, tt.wantError)
			}
			if clients.n != 0 {
				t.Error("a client was created for a refused registration")
			}
		})
	}
}

func TestRegisterHandler_registersAPublicMCPClientWithValuesTheServerChooses(t *testing.T) {
	// Arrange
	clients := &fakeMCPClients{}
	h := &hydralogin.RegisterHandler{Clients: clients, Records: &fakeMCPRecords{}}
	body := `{"client_name":"Agent A","redirect_uris":["http://127.0.0.1:5555/cb","cursor://auth/cb"],"grant_types":["authorization_code"],"scope":"mcp:read","software_id":"ignored"}`

	// Act
	rec := register(t, h, "application/json", body)

	// Assert
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body %s", rec.Code, rec.Body)
	}
	want := hydralogin.MCPClientSpec{ID: clients.got.ID, Name: "Agent A", RedirectURIs: []string{"http://127.0.0.1:5555/cb", "cursor://auth/cb"}}
	if !reflect.DeepEqual(clients.got, want) {
		t.Errorf("spec = %+v, want %+v", clients.got, want)
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp["client_id"] != clients.got.ID || resp["token_endpoint_auth_method"] != "none" {
		t.Errorf("response = %v", resp)
	}
	if _, ok := resp["client_secret"]; ok {
		t.Error("a public client must not get a secret")
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
}

func TestRegisterHandler_allowsHTTPSRedirectsOnlyForConfiguredHosts(t *testing.T) {
	// Arrange
	h := &hydralogin.RegisterHandler{Clients: &fakeMCPClients{}, Records: &fakeMCPRecords{}, AllowedRedirectHosts: []string{"app.example.com"}}

	// Act
	allowed := register(t, h, "application/json", `{"redirect_uris":["https://app.example.com/cb"]}`)
	refused := register(t, h, "application/json", `{"redirect_uris":["https://other.example.com/cb"]}`)

	// Assert
	if allowed.Code != http.StatusCreated {
		t.Errorf("configured host: status = %d, want 201", allowed.Code)
	}
	if refused.Code != http.StatusBadRequest {
		t.Errorf("other host: status = %d, want 400", refused.Code)
	}
}

// vsCodeRegistration is what VS Code sends (read from its build on 2026-12-16).
const vsCodeRegistration = `{"client_name":"Visual Studio Code","client_uri":"https://code.visualstudio.com","grant_types":["authorization_code","refresh_token","urn:ietf:params:oauth:grant-type:device_code"],"response_types":["code"],"redirect_uris":["https://insiders.vscode.dev/redirect","https://vscode.dev/redirect","http://127.0.0.1/","http://127.0.0.1:33418/"],"token_endpoint_auth_method":"none","application_type":"native"}`

// A client offers several ways back and every grant it knows; it is registered
// with the ones this server allows rather than refused (RFC 7591 section 3.2.1).
func TestRegisterHandler_leavesOutWhatItDoesNotAllowFromVSCode(t *testing.T) {
	tests := []struct {
		name  string
		hosts []string
		want  []string
	}{
		{"hosts allowed", []string{"vscode.dev", "insiders.vscode.dev"}, []string{"https://insiders.vscode.dev/redirect", "https://vscode.dev/redirect", "http://127.0.0.1/", "http://127.0.0.1:33418/"}},
		{"no https host allowed", nil, []string{"http://127.0.0.1/", "http://127.0.0.1:33418/"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			clients := &fakeMCPClients{}
			h := &hydralogin.RegisterHandler{Clients: clients, Records: &fakeMCPRecords{}, AllowedRedirectHosts: tt.hosts}

			// Act
			rec := register(t, h, "application/json", vsCodeRegistration)

			// Assert
			if rec.Code != http.StatusCreated {
				t.Fatalf("status = %d, want 201; body %s", rec.Code, rec.Body)
			}
			if !reflect.DeepEqual(clients.got.RedirectURIs, tt.want) {
				t.Errorf("redirect uris = %v, want %v", clients.got.RedirectURIs, tt.want)
			}
			var resp struct {
				GrantTypes   []string `json:"grant_types"`
				RedirectURIs []string `json:"redirect_uris"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(resp.GrantTypes, []string{"authorization_code", "refresh_token"}) {
				t.Errorf("grant types = %v: the device grant must not be given", resp.GrantTypes)
			}
			if !reflect.DeepEqual(resp.RedirectURIs, tt.want) {
				t.Errorf("response redirect uris = %v, want %v", resp.RedirectURIs, tt.want)
			}
		})
	}
}

// Only an https host that is not listed is left out. A URI that is wrong in
// itself still refuses the whole registration.
func TestRegisterHandler_refusesADangerousURIBesideAnAllowedOne(t *testing.T) {
	h := &hydralogin.RegisterHandler{Clients: &fakeMCPClients{}, Records: &fakeMCPRecords{}}

	rec := register(t, h, "application/json", `{"redirect_uris":["http://127.0.0.1/cb","http://evil.example/cb"]}`)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400; body %s", rec.Code, rec.Body)
	}
}

func TestRegisterHandler_namesAnUnnamedClient(t *testing.T) {
	// Arrange
	clients := &fakeMCPClients{}
	h := &hydralogin.RegisterHandler{Clients: clients, Records: &fakeMCPRecords{}}

	// Act
	rec := register(t, h, "application/json", `{"redirect_uris":["http://localhost/cb"]}`)

	// Assert
	if rec.Code != http.StatusCreated || clients.got.Name == "" {
		t.Errorf("status = %d, name = %q; want 201 and a default name", rec.Code, clients.got.Name)
	}
}

func TestRegisterHandler_requiresJSONAndBoundsTheBody(t *testing.T) {
	h := &hydralogin.RegisterHandler{Clients: &fakeMCPClients{}, Records: &fakeMCPRecords{}}

	if rec := register(t, h, "text/plain", `{"redirect_uris":["http://127.0.0.1/cb"]}`); rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("non-JSON: status = %d, want 415", rec.Code)
	}
	big := `{"redirect_uris":["http://127.0.0.1/cb"],"client_name":"` + strings.Repeat("a", 20<<10) + `"}`
	if rec := register(t, h, "application/json", big); rec.Code != http.StatusBadRequest {
		t.Errorf("oversized: status = %d, want 400", rec.Code)
	}
}

func TestRegisterHandler_hidesBackendFailures(t *testing.T) {
	// Arrange
	h := &hydralogin.RegisterHandler{Clients: &fakeMCPClients{err: errors.New("hydra: 10.0.0.1 refused")}, Records: &fakeMCPRecords{}}

	// Act
	rec := register(t, h, "application/json", `{"redirect_uris":["http://127.0.0.1/cb"]}`)

	// Assert
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "10.0.0.1") {
		t.Errorf("body leaks the backend error: %s", rec.Body)
	}
}

// Recording first means a process stop between the two writes leaves a record the
// cleanup finds, never a Hydra client nothing knows about.
func TestRegisterHandler_recordsTheClientBeforeCreatingIt(t *testing.T) {
	calls := []string{}
	clients := &fakeMCPClients{calls: &calls}
	records := &fakeMCPRecords{calls: &calls}
	h := &hydralogin.RegisterHandler{Clients: clients, Records: records}

	rec := register(t, h, "application/json", `{"client_name":"Agent","redirect_uris":["http://127.0.0.1/cb"]}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body %s", rec.Code, rec.Body)
	}
	id := clients.got.ID
	if id == "" || !reflect.DeepEqual(calls, []string{"record " + id, "hydra " + id}) {
		t.Errorf("calls = %v, want the record then the client for one id", calls)
	}
	if want := [][2]string{{id, "Agent"}}; !reflect.DeepEqual(records.created, want) {
		t.Errorf("records = %v, want %v", records.created, want)
	}
	if !strings.Contains(rec.Body.String(), `"client_id":"`+id+`"`) {
		t.Errorf("body %s lacks the client id", rec.Body)
	}
}

func TestRegisterHandler_createsNoClientItCannotRecord(t *testing.T) {
	clients := &fakeMCPClients{}
	h := &hydralogin.RegisterHandler{Clients: clients, Records: &fakeMCPRecords{err: errors.New("db down")}}

	rec := register(t, h, "application/json", `{"redirect_uris":["http://127.0.0.1/cb"]}`)

	if rec.Code != http.StatusInternalServerError || clients.n != 0 {
		t.Errorf("status = %d, created = %d; want 500 and no client", rec.Code, clients.n)
	}
}
