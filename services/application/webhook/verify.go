// Package webhook receives Git push webhooks and turns them into Builds
// (ADR-0084). Nothing in a request is trusted until its signature has been
// verified against the Application's own webhook secret.
package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
)

// Provider is the Git hosting service that sent a webhook.
type Provider string

const (
	ProviderGitHub Provider = "github"
	ProviderGitLab Provider = "gitlab"
)

const (
	headerGitHubSignature = "X-Hub-Signature-256"
	headerGitLabToken     = "X-Gitlab-Token"
	githubSignaturePrefix = "sha256="
)

var errBadSignature = errors.New("webhook: signature verification failed")

// verify authenticates a request against secret and reports which provider
// sent it. GitHub signs the body with HMAC-SHA256; GitLab echoes the secret in
// a header. Both are compared in constant time. An empty secret never
// verifies, so an unconfigured Application cannot be triggered by an empty
// GitLab token.
func verify(h http.Header, body, secret []byte) (Provider, error) {
	if len(secret) == 0 {
		return "", errBadSignature
	}
	if sig := h.Get(headerGitHubSignature); sig != "" {
		return ProviderGitHub, verifyGitHub(sig, body, secret)
	}
	if token := h.Get(headerGitLabToken); token != "" {
		if subtle.ConstantTimeCompare([]byte(token), secret) != 1 {
			return ProviderGitLab, errBadSignature
		}
		return ProviderGitLab, nil
	}
	return "", errBadSignature
}

func verifyGitHub(signature string, body, secret []byte) error {
	hexSum, ok := strings.CutPrefix(signature, githubSignaturePrefix)
	if !ok {
		return errBadSignature
	}
	got, err := hex.DecodeString(hexSum)
	if err != nil {
		return errBadSignature
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	if !hmac.Equal(got, mac.Sum(nil)) {
		return errBadSignature
	}
	return nil
}
