package tokenverify

import "strings"

// BearerToken returns the token of a single "Authorization: Bearer <token>"
// header value. The scheme is matched case-insensitively; anything else
// (empty value, another scheme, empty token) is not a usable credential.
func BearerToken(authorization string) (string, bool) {
	scheme, token, found := strings.Cut(authorization, " ")
	token = strings.TrimSpace(token)
	if !found || !strings.EqualFold(scheme, "bearer") || token == "" {
		return "", false
	}
	return token, true
}
