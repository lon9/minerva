package hydralogin

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"slices"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/mcpaccess"
)

// ConsentHandler implements GET and POST /iam/consent (design doc 7).
//
// minerva's own clients (Web Console, Operator Console, CLI), listed in
// FirstPartyClients, are not asked: it grants exactly the scope Hydra reports as
// requested. Any other client that is not an MCP client is refused, so a client
// that reaches Hydra by some other route gets no token without a user's consent. The granted audience is
// always GatewayAudience regardless of what the authorize request named,
// because generic OAuth 2.1 clients do not send Hydra's proprietary "audience"
// parameter and a token with no `aud` claim is rejected by pkg/tokenverify.
//
// An MCP client (registered with the audience mcpaccess.Audience) acts for the
// user as an outside program, so the user is asked what it may do (ADR-0034):
// only read, or also change. Its token gets that audience and those scopes.
//
// A device flow (ADR-0166) is always asked about, minerva's own CLI included:
// anyone can start one and send the user its code (RFC 8628 §5.4). The page
// names the account, the client and the code, and is shown only to the browser
// that typed the code.
type ConsentHandler struct {
	Hydra             HydraAdmin
	FirstPartyClients []string
	// MCPClients records which User each MCP client belongs to (ADR-0165).
	MCPClients MCPClientClaimer
	// Accounts names the signed-in User on the device confirmation.
	Accounts UserGetter
	// Secure sets the Secure attribute on the confirmation's cookies.
	Secure bool
}

// UserGetter reads a User (db/repo.UserRepository).
type UserGetter interface {
	GetByID(ctx context.Context, id string) (repo.User, error)
}

// MaxMCPClientsPerUser is how many MCP clients one User may have (ADR-0165).
const MaxMCPClientsPerUser = 20

// MCPClientClaimer makes a registered MCP client a User's
// (db/repo.MCPClientRepository).
type MCPClientClaimer interface {
	Claim(ctx context.Context, clientID, userID string, limit int) error
}

const (
	accessRead  = "read"
	accessWrite = "write"
	accessDeny  = "deny"
	accessAllow = "allow"
)

func (h *ConsentHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Refuses a form posted from another site.
	if err := http.NewCrossOriginProtection().Check(r); err != nil {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}

	challenge := r.URL.Query().Get("consent_challenge")
	if r.Method == http.MethodPost {
		challenge = r.PostFormValue("consent_challenge")
	}
	if challenge == "" {
		http.Error(w, "missing consent_challenge", http.StatusBadRequest)
		return
	}

	consent, err := h.Hydra.GetConsentRequest(r.Context(), challenge)
	if err != nil {
		http.Error(w, "invalid consent_challenge", http.StatusBadRequest)
		return
	}
	isMCP := slices.Contains(consent.ClientAudience, mcpaccess.Audience)

	switch {
	case !isMCP && !h.isFirstParty(consent.ClientID):
		slog.WarnContext(r.Context(), "iam-admin: refused consent for an unknown client", "client_id", consent.ClientID)
		http.Error(w, "this client is not allowed", http.StatusForbidden)
	case !isMCP && !consent.DeviceFlow && r.Method == http.MethodGet:
		h.accept(w, r, challenge, consent.RequestedScope, GatewayAudience, http.StatusFound)
	case !isMCP && !consent.DeviceFlow:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	case r.Method == http.MethodGet:
		h.ask(w, r, challenge, consent, isMCP)
	default:
		h.decide(w, r, challenge, consent, isMCP)
	}
}

// ask renders the page the user decides on.
func (h *ConsentHandler) ask(w http.ResponseWriter, r *http.Request, challenge string, consent ConsentRequest, isMCP bool) {
	page := consentPageData{
		ClientName: consent.ClientName, Challenge: challenge, MCP: isMCP,
		OfferWrite: mayOfferWrite(consent.RequestedScope), RedirectURIs: consent.RedirectURIs,
	}
	if consent.DeviceFlow {
		page.UserCode = cookieValue(r, DeviceCodeCookieName)
		if page.UserCode == "" {
			http.Error(w, "Enter the code in this browser: open the link your program printed again.", http.StatusForbidden)
			return
		}
		user, err := h.Accounts.GetByID(r.Context(), consent.Subject)
		if err != nil {
			slog.ErrorContext(r.Context(), "iam-admin: read the signed-in user", "err", err)
			http.Error(w, "failed to read the signed-in account", http.StatusInternalServerError)
			return
		}
		page.Account = user.Email
		page.ConfirmToken = rand.Text()
		setDeviceCookie(w, deviceConfirmCookie, page.ConfirmToken, "/iam/consent", http.SameSiteStrictMode, h.Secure)
	}
	renderConsentPage(w, page)
}

// isFirstParty reports whether clientID is one of minerva's own. An unset
// client id in the configuration never matches.
func (h *ConsentHandler) isFirstParty(clientID string) bool {
	return clientID != "" && slices.Contains(h.FirstPartyClients, clientID)
}

// decide applies the user's choice.
func (h *ConsentHandler) decide(w http.ResponseWriter, r *http.Request, challenge string, consent ConsentRequest, isMCP bool) {
	if consent.DeviceFlow && !sameToken(cookieValue(r, deviceConfirmCookie), r.PostFormValue("confirm_token")) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if consent.DeviceFlow {
		// The typed code is spent: it must not label another sign-in.
		http.SetCookie(w, &http.Cookie{Name: DeviceCodeCookieName, Path: "/iam/consent", MaxAge: -1, HttpOnly: true, Secure: h.Secure})
	}
	switch access := r.PostFormValue("access"); {
	case access == accessDeny:
		redirectTo, err := h.Hydra.RejectConsentRequest(r.Context(), challenge)
		if err != nil {
			http.Error(w, "failed to reject consent request", http.StatusBadGateway)
			return
		}
		// A device client has no redirect URI, so Hydra has only an error to show.
		if consent.DeviceFlow {
			renderDeviceMessage(w, "Denied. The program was not given access; stop it in your terminal.")
			return
		}
		http.Redirect(w, r, redirectTo, http.StatusSeeOther)
	case isMCP && (access == accessRead || access == accessWrite):
		if !h.claim(w, r, consent) {
			return
		}
		scope := grantedScope(consent.RequestedScope, access == accessWrite)
		h.accept(w, r, challenge, scope, mcpaccess.Audience, http.StatusSeeOther)
	case !isMCP && access == accessAllow:
		h.accept(w, r, challenge, consent.RequestedScope, GatewayAudience, http.StatusSeeOther)
	default:
		http.Error(w, "unknown access choice", http.StatusBadRequest)
	}
}

// claim records the client as the User's before it is granted anything. It
// writes the refusal and returns false when it cannot.
func (h *ConsentHandler) claim(w http.ResponseWriter, r *http.Request, consent ConsentRequest) bool {
	if consent.Subject == "" {
		http.Error(w, "no signed-in user", http.StatusForbidden)
		return false
	}
	err := h.MCPClients.Claim(r.Context(), consent.ClientID, consent.Subject, MaxMCPClientsPerUser)
	switch {
	case err == nil:
		return true
	case errors.Is(err, repo.ErrMCPClientLimit):
		http.Error(w, fmt.Sprintf("You already have %d MCP clients. Remove one you no longer use (minerva iam mcp-clients list, then minerva iam mcp-clients delete CLIENT_ID, or the Web Console), then connect again.", MaxMCPClientsPerUser), http.StatusForbidden)
	case errors.Is(err, repo.ErrMCPClientOwned):
		http.Error(w, "This client is already another user's. Remove this server from your MCP client and add it again so it registers a new one.", http.StatusForbidden)
	case errors.Is(err, repo.ErrNotFound):
		http.Error(w, "This client is not registered, or it expired. Remove this server from your MCP client and add it again so it registers anew.", http.StatusForbidden)
	default:
		slog.ErrorContext(r.Context(), "iam-admin: record mcp consent", "client_id", consent.ClientID, "err", err)
		http.Error(w, "failed to record the consent", http.StatusInternalServerError)
	}
	return false
}

func (h *ConsentHandler) accept(w http.ResponseWriter, r *http.Request, challenge string, scope []string, audience string, status int) {
	redirectTo, err := h.Hydra.AcceptConsentRequest(r.Context(), challenge, scope, []string{audience})
	if err != nil {
		http.Error(w, "failed to accept consent request", http.StatusBadGateway)
		return
	}
	http.Redirect(w, r, redirectTo, status)
}

// mayOfferWrite reports whether write access can be offered: a client that named
// MCP scopes is never given more than it asked for.
func mayOfferWrite(requested []string) bool {
	namedMCPScope := slices.Contains(requested, mcpaccess.ScopeRead) || slices.Contains(requested, mcpaccess.ScopeWrite)
	return !namedMCPScope || slices.Contains(requested, mcpaccess.ScopeWrite)
}

// grantedScope is the requested scopes with the MCP ones replaced by the user's
// choice. Reading is part of every grant.
func grantedScope(requested []string, write bool) []string {
	granted := slices.DeleteFunc(slices.Clone(requested), func(s string) bool {
		return s == mcpaccess.ScopeRead || s == mcpaccess.ScopeWrite
	})
	granted = append(granted, mcpaccess.ScopeRead)
	if write && mayOfferWrite(requested) {
		granted = append(granted, mcpaccess.ScopeWrite)
	}
	return granted
}

type consentPageData struct {
	ClientName, Challenge string
	// MCP offers read or write access; minerva's CLI only allow or deny.
	MCP, OfferWrite bool
	RedirectURIs    []string
	// UserCode, Account and ConfirmToken are set for a device flow.
	UserCode, Account, ConfirmToken string
}

// The default choice is the narrower one.
var consentPage = template.Must(template.New("consent").Parse(`<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Allow access to minerva?</title></head>
<body>
<h1>Allow {{.ClientName}} to access minerva?</h1>
{{if .MCP}}<p><strong>Unverified client.</strong> The name is chosen by the program itself and nobody has checked it.</p>{{end}}
{{if .UserCode}}<p>Signed in as <strong>{{.Account}}</strong>.</p>
<p>Code: <strong>{{.UserCode}}</strong></p>
<p><strong>Only allow this if you just started this sign-in yourself and your program shows the same code.</strong></p>{{end}}
<p>It acts as you, within the permissions you have.</p>
{{if .RedirectURIs}}<p>After you decide, your browser returns to:</p>
<ul>{{range .RedirectURIs}}<li><code>{{.}}</code></li>{{end}}</ul>{{end}}
<form method="post" action="/iam/consent">
<input type="hidden" name="consent_challenge" value="{{.Challenge}}">
{{if .ConfirmToken}}<input type="hidden" name="confirm_token" value="{{.ConfirmToken}}">{{end}}
{{if .MCP}}<p><label><input type="radio" name="access" value="read" checked> Read only</label></p>
{{if .OfferWrite}}<p><label><input type="radio" name="access" value="write"> Read and change, including deleting resources</label></p>{{end}}
<p><button type="submit">Allow</button></p>{{else}}<p><button type="submit" name="access" value="allow">Allow</button></p>{{end}}
</form>
<form method="post" action="/iam/consent">
<input type="hidden" name="consent_challenge" value="{{.Challenge}}">
{{if .ConfirmToken}}<input type="hidden" name="confirm_token" value="{{.ConfirmToken}}">{{end}}
<button type="submit" name="access" value="deny">Deny</button>
</form>
</body>
</html>
`))

func renderConsentPage(w http.ResponseWriter, data consentPageData) {
	var page bytes.Buffer
	if err := consentPage.Execute(&page, data); err != nil {
		http.Error(w, "failed to render the consent page", http.StatusInternalServerError)
		return
	}
	pageHeaders(w)
	_, _ = w.Write(page.Bytes())
}
