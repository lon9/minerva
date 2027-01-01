package hydralogin

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"unicode"
)

// The human side of the OAuth 2.0 device authorization grant (RFC 8628). Hydra
// runs the grant; it has no pages of its own, so minerva serves the page the
// user types the user_code into (DeviceVerifyHandler, urls.device.verification),
// the confirmation (ConsentHandler) and the closing page (ADR-0166).
//
// RFC 8628 §5.4: an attacker who starts a login can ask a victim to finish it.
// So nothing is granted without the user choosing to on a page that names the
// account, the client and the code. Hydra's CSRF cookies keep the whole chain in
// one browser, and the confirmation also wants the code that browser typed.
const (
	deviceCSRFCookieName = "iam_device_csrf"
	// DeviceCodeCookieName carries the typed user_code to the confirmation
	// page. It is SameSite=Lax because Hydra navigates there from its own origin.
	DeviceCodeCookieName = "iam_device_code"
	deviceConfirmCookie  = "iam_device_confirm"

	// deviceCookieSeconds matches Hydra's ttl.device_user_code.
	deviceCookieSeconds = 600
)

// ErrDeviceCodeRejected means Hydra accepts neither the code nor the challenge:
// mistyped, used or expired.
var ErrDeviceCodeRejected = errors.New("hydralogin: device user code rejected")

// DeviceCodeAccepter is Hydra's device verification Admin API.
type DeviceCodeAccepter interface {
	AcceptDeviceUserCode(ctx context.Context, challenge, userCode string) (redirectTo string, err error)
}

// DeviceVerifyHandler serves GET and POST /iam/device/verify. GET only renders
// the form, even when the link carries the code.
type DeviceVerifyHandler struct {
	Hydra DeviceCodeAccepter
	// Secure sets the Secure attribute on the cookies; true when IAM Admin is
	// served over HTTPS.
	Secure bool
}

func (h *DeviceVerifyHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		token := rand.Text()
		setDeviceCookie(w, deviceCSRFCookieName, token, "/iam/device", http.SameSiteStrictMode, h.Secure)
		renderDevicePage(w, devicePageData{
			Challenge: r.URL.Query().Get("device_challenge"), CSRFToken: token,
			UserCode: r.URL.Query().Get("user_code"),
		})
	case http.MethodPost:
		h.submit(w, r)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (h *DeviceVerifyHandler) submit(w http.ResponseWriter, r *http.Request) {
	if err := http.NewCrossOriginProtection().Check(r); err != nil {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	token := cookieValue(r, deviceCSRFCookieName)
	if !sameToken(token, r.PostFormValue("csrf_token")) {
		http.Error(w, "forbidden: open the link your program printed again", http.StatusForbidden)
		return
	}
	page := devicePageData{Challenge: r.PostFormValue("device_challenge"), CSRFToken: token, UserCode: normalizeUserCode(r.PostFormValue("user_code"))}
	if page.Challenge == "" || page.UserCode == "" {
		renderDevicePage(w, page)
		return
	}
	redirectTo, err := h.Hydra.AcceptDeviceUserCode(r.Context(), page.Challenge, page.UserCode)
	switch {
	case errors.Is(err, ErrDeviceCodeRejected):
		// The status tells guessing from a misconfiguration; the code is never logged.
		slog.WarnContext(r.Context(), "iam-admin: device user code rejected", "err", err)
		page.Message = "That code is invalid or expired. Check the code your program shows, or start the sign-in again."
		renderDevicePage(w, page)
	case err != nil:
		slog.ErrorContext(r.Context(), "iam-admin: accept device user code", "err", err)
		http.Error(w, "failed to check the code", http.StatusBadGateway)
	default:
		setDeviceCookie(w, DeviceCodeCookieName, page.UserCode, "/iam/consent", http.SameSiteLaxMode, h.Secure)
		http.Redirect(w, r, redirectTo, http.StatusSeeOther)
	}
}

// normalizeUserCode accepts the code however it was typed. Hydra's character
// set is configured to upper-case letters and digits only.
func normalizeUserCode(raw string) string {
	return strings.ToUpper(strings.Map(func(r rune) rune {
		if r == '-' || unicode.IsSpace(r) {
			return -1
		}
		return r
	}, raw))
}

// DeviceDoneHandler serves GET /iam/device/done (urls.device.success).
type DeviceDoneHandler struct{}

func (DeviceDoneHandler) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	renderDeviceMessage(w, "Signed in. You may close this window and return to your terminal.")
}

// DeviceConfigHandler serves GET /iam/device/config: the connection settings a
// CLI needs, so a profile is created from this one public URL. It carries no
// secret and needs no authentication.
type DeviceConfigHandler struct {
	ClientID string
	// HydraPublicURL is Hydra's public API as the CLI's host reaches it.
	HydraPublicURL string
	// Endpoint and OperatorEndpoint are the gRPC gateway addresses for the
	// tenant and operator CLIs. Each is omitted when empty.
	Endpoint         string
	OperatorEndpoint string
}

func (h *DeviceConfigHandler) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	hydra := strings.TrimSuffix(h.HydraPublicURL, "/")
	body := map[string]string{
		"client_id":                     h.ClientID,
		"device_authorization_endpoint": hydra + "/oauth2/device/auth",
		"token_endpoint":                hydra + "/oauth2/token",
	}
	if h.Endpoint != "" {
		body["endpoint"] = h.Endpoint
	}
	if h.OperatorEndpoint != "" {
		body["operator_endpoint"] = h.OperatorEndpoint
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

func setDeviceCookie(w http.ResponseWriter, name, value, path string, sameSite http.SameSite, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: path, MaxAge: deviceCookieSeconds,
		HttpOnly: true, Secure: secure, SameSite: sameSite,
	})
}

func cookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}

// sameToken is the double-submit check: cookie and form field must be equal and
// non-empty.
func sameToken(cookie, field string) bool {
	return cookie != "" && subtle.ConstantTimeCompare([]byte(cookie), []byte(field)) == 1
}

// pageHeaders keeps a sign-in page out of caches, frames and referrers.
func pageHeaders(w http.ResponseWriter) {
	header := w.Header()
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("Cache-Control", "no-store")
	header.Set("Referrer-Policy", "no-referrer")
	// No form-action: submitting redirects on to Hydra and the client.
	header.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
}

type devicePageData struct {
	Message, Challenge, CSRFToken, UserCode string
}

var devicePage = template.Must(template.New("device").Parse(`<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>minerva sign-in</title></head>
<body>
<h1>minerva sign-in</h1>
{{if .Challenge}}{{with .Message}}<p>{{.}}</p>{{end}}
<p>Enter the code your program shows. Continue only if you started this sign-in yourself.</p>
<form method="post" action="/iam/device/verify">
<input type="hidden" name="device_challenge" value="{{.Challenge}}">
<input type="hidden" name="csrf_token" value="{{.CSRFToken}}">
<input type="text" name="user_code" value="{{.UserCode}}" autofocus autocomplete="off" autocapitalize="characters">
<button type="submit">Continue</button>
</form>{{else}}<p>Open the link your program printed to sign in.</p>{{end}}
</body>
</html>
`))

func renderDevicePage(w http.ResponseWriter, data devicePageData) {
	pageHeaders(w)
	_ = devicePage.Execute(w, data)
}

var deviceMessagePage = template.Must(template.New("message").Parse(`<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>minerva sign-in</title></head>
<body><h1>minerva sign-in</h1><p>{{.}}</p></body>
</html>
`))

func renderDeviceMessage(w http.ResponseWriter, message string) {
	pageHeaders(w)
	_ = deviceMessagePage.Execute(w, message)
}
