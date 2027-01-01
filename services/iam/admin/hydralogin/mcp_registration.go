package hydralogin

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/lon9/minerva/pkg/mcpaccess"
)

const (
	maxRegistrationBody = 16 << 10
	maxClientNameRunes  = 128
	maxRedirectURIs     = 5
	maxRedirectURILen   = 2048
	defaultClientName   = "MCP client"
	deviceCodeGrant     = "urn:ietf:params:oauth:grant-type:device_code"
	unlistedHTTPSHost   = "this https host is not allowed as a redirect URI"
)

// mcpClientScopes is the most an MCP client is registered for; the user narrows
// it at consent (ConsentHandler).
var mcpClientScopes = []string{"openid", "offline_access", "offline", mcpaccess.ScopeRead, mcpaccess.ScopeWrite}

var (
	loopbackHosts = []string{"127.0.0.1", "::1", "localhost"}
	// Schemes that must never be a custom-scheme redirect target. http and https
	// have their own rules.
	blockedSchemes = []string{"javascript", "data", "file", "vbscript", "about", "blob", "ftp", "ws", "wss"}
	schemePattern  = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)
)

// MCPClientSpec is what a registration may choose: a name for display and where
// the browser returns to. Everything else about the client is fixed by the server.
type MCPClientSpec struct {
	// ID is the client_id, chosen by the server before the client exists.
	ID           string
	Name         string
	RedirectURIs []string
}

// MCPClientCreator creates the Hydra client for an accepted registration.
type MCPClientCreator interface {
	CreateMCPClient(ctx context.Context, spec MCPClientSpec) error
}

// MCPClientRecorder records a registered client (db/repo.MCPClientRepository).
type MCPClientRecorder interface {
	Create(ctx context.Context, clientID, name string) error
}

// RegisterHandler implements POST /iam/register, the RFC 7591 registration
// endpoint MCP clients find through the authorization server metadata (ADR-0165).
//
// It needs no credentials, so it accepts only registrations that can do nothing
// until a user consents: a public client, the MCP audience, the MCP scopes. A
// request outside that range is refused with invalid_client_metadata (or
// invalid_redirect_uri); the values of the client are chosen here, never taken
// from the request.
//
// Two things real hosts send are left out instead, because they offer them as
// alternatives (RFC 7591 section 3.2.1): the device grant beside the grants
// that are allowed, and an https redirect URI on a host that is not
// allowed beside one that is. The response lists what was registered.
type RegisterHandler struct {
	Clients MCPClientCreator
	Records MCPClientRecorder
	// AllowedRedirectHosts are the hosts an https redirect URI may use. Loopback
	// http and custom schemes are always allowed.
	AllowedRedirectHosts []string
}

type registrationRequest struct {
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	Scope                   string   `json:"scope"`
	Audience                []string `json:"audience"`
}

type registrationError struct{ code, description string }

func (h *RegisterHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/json" {
		writeRegistrationError(w, http.StatusUnsupportedMediaType, registrationError{"invalid_client_metadata", "Content-Type must be application/json"})
		return
	}
	var req registrationRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRegistrationBody)).Decode(&req); err != nil {
		writeRegistrationError(w, http.StatusBadRequest, registrationError{"invalid_client_metadata", "the body must be a JSON object of at most 16 KiB"})
		return
	}
	spec, rejection := h.validate(req)
	if rejection != nil {
		writeRegistrationError(w, http.StatusBadRequest, *rejection)
		return
	}

	// The record comes first: a client that exists only in Hydra could never be
	// cleaned up, while a record without one expires like any unconsented client.
	spec.ID = uuid.NewString()
	err := h.Records.Create(r.Context(), spec.ID, spec.Name)
	if err == nil {
		err = h.Clients.CreateMCPClient(r.Context(), spec)
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "iam-admin: register mcp client", "client_id", spec.ID, "err", err)
		writeRegistrationError(w, http.StatusInternalServerError, registrationError{"server_error", "failed to register the client"})
		return
	}
	writeRegistrationJSON(w, http.StatusCreated, map[string]any{
		"client_id":                  spec.ID,
		"client_name":                spec.Name,
		"redirect_uris":              spec.RedirectURIs,
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
		"scope":                      strings.Join(mcpClientScopes, " "),
	})
}

func (h *RegisterHandler) validate(req registrationRequest) (MCPClientSpec, *registrationError) {
	reject := func(code, format string, args ...any) (MCPClientSpec, *registrationError) {
		return MCPClientSpec{}, &registrationError{code, fmt.Sprintf(format, args...)}
	}

	if len(req.RedirectURIs) == 0 || len(req.RedirectURIs) > maxRedirectURIs {
		return reject("invalid_redirect_uri", "redirect_uris must list 1 to %d URIs", maxRedirectURIs)
	}
	var redirects []string
	for _, raw := range req.RedirectURIs {
		switch msg := h.redirectURIProblem(raw); msg {
		case "":
			redirects = append(redirects, raw)
		case unlistedHTTPSHost:
		default:
			return reject("invalid_redirect_uri", "%s", msg)
		}
	}
	if len(redirects) == 0 {
		return reject("invalid_redirect_uri", "%s", unlistedHTTPSHost)
	}
	if m := req.TokenEndpointAuthMethod; m != "" && m != "none" {
		return reject("invalid_client_metadata", "token_endpoint_auth_method must be none: only public clients are registered")
	}
	grants := slices.DeleteFunc(slices.Clone(req.GrantTypes), func(g string) bool { return g == deviceCodeGrant })
	if !subset(grants, "authorization_code", "refresh_token") || (len(req.GrantTypes) > 0 && len(grants) == 0) {
		return reject("invalid_client_metadata", "grant_types may only be authorization_code and refresh_token")
	}
	if !subset(req.ResponseTypes, "code") {
		return reject("invalid_client_metadata", "response_types may only be code")
	}
	if !subset(strings.Fields(req.Scope), mcpClientScopes...) {
		return reject("invalid_client_metadata", "scope may only be %s", strings.Join(mcpClientScopes, ", "))
	}
	if !subset(req.Audience, mcpaccess.Audience) {
		return reject("invalid_client_metadata", "audience may only be %s", mcpaccess.Audience)
	}

	name := strings.TrimSpace(req.ClientName)
	if utf8.RuneCountInString(name) > maxClientNameRunes {
		return reject("invalid_client_metadata", "client_name must be at most %d characters", maxClientNameRunes)
	}
	if strings.ContainsFunc(name, unicode.IsControl) {
		return reject("invalid_client_metadata", "client_name must not contain control characters")
	}
	// The consent page headlines this name; none may pass for minerva's CLI.
	if strings.EqualFold(strings.Join(strings.Fields(name), " "), cliClientName) {
		return reject("invalid_client_metadata", "client_name %q is reserved", cliClientName)
	}
	if name == "" {
		name = defaultClientName
	}
	return MCPClientSpec{Name: name, RedirectURIs: redirects}, nil
}

// redirectURIProblem returns why raw cannot be a redirect URI, or "".
func (h *RegisterHandler) redirectURIProblem(raw string) string {
	if len(raw) > maxRedirectURILen {
		return "a redirect URI is too long"
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return "redirect_uris must be absolute URIs"
	}
	if u.Fragment != "" || strings.Contains(raw, "#") {
		return "a redirect URI must not have a fragment"
	}
	if u.User != nil {
		return "a redirect URI must not carry user information"
	}
	switch u.Scheme {
	case "http":
		if !slices.Contains(loopbackHosts, u.Hostname()) {
			return "http redirect URIs must be loopback (127.0.0.1, [::1] or localhost)"
		}
	case "https":
		if !slices.Contains(h.AllowedRedirectHosts, u.Hostname()) {
			return unlistedHTTPSHost
		}
	default:
		if !schemePattern.MatchString(u.Scheme) || slices.Contains(blockedSchemes, u.Scheme) {
			return "this redirect URI scheme is not allowed"
		}
	}
	return ""
}

// subset reports whether every value is one of allowed. An empty list is fine:
// the server then uses its own value.
func subset(values []string, allowed ...string) bool {
	return !slices.ContainsFunc(values, func(v string) bool { return !slices.Contains(allowed, v) })
}

func writeRegistrationError(w http.ResponseWriter, status int, e registrationError) {
	writeRegistrationJSON(w, status, map[string]string{"error": e.code, "error_description": e.description})
}

func writeRegistrationJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
