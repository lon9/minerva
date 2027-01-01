package hydralogin

import "net/http"

// LogoutHandler implements GET /iam/logout (design doc 5.1): Hydra's
// RP-Initiated Logout (/oauth2/sessions/logout, called by
// @minerva/auth's handleLogout with id_token_hint) redirects the browser
// here with a logout_challenge. Phase1 has no logout confirmation screen
// (same rationale as ConsentHandler not showing a consent screen for
// first-party clients), so it accepts the challenge outright.
type LogoutHandler struct {
	Hydra HydraAdmin
}

func (h *LogoutHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	challenge := r.URL.Query().Get("logout_challenge")
	if challenge == "" {
		http.Error(w, "missing logout_challenge", http.StatusBadRequest)
		return
	}

	if err := h.Hydra.GetLogoutRequest(r.Context(), challenge); err != nil {
		http.Error(w, "invalid logout_challenge", http.StatusBadRequest)
		return
	}

	redirectTo, err := h.Hydra.AcceptLogoutRequest(r.Context(), challenge)
	if err != nil {
		http.Error(w, "failed to accept logout request", http.StatusBadGateway)
		return
	}

	http.Redirect(w, r, redirectTo, http.StatusFound)
}
