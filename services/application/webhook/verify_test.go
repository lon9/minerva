package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"testing"
)

func githubSignature(secret, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestVerifyDetectsProviderAndChecksSignature(t *testing.T) {
	secret := []byte("s3cret")
	body := []byte(`{"ref":"refs/heads/main"}`)

	tests := []struct {
		name         string
		headers      map[string]string
		wantProvider Provider
		wantErr      bool
	}{
		{"github valid", map[string]string{"X-Hub-Signature-256": githubSignature(secret, body)}, ProviderGitHub, false},
		{"github wrong secret", map[string]string{"X-Hub-Signature-256": githubSignature([]byte("other"), body)}, ProviderGitHub, true},
		{"github missing prefix", map[string]string{"X-Hub-Signature-256": "deadbeef"}, ProviderGitHub, true},
		{"github non-hex", map[string]string{"X-Hub-Signature-256": "sha256=zz"}, ProviderGitHub, true},
		{"gitlab valid", map[string]string{"X-Gitlab-Token": "s3cret"}, ProviderGitLab, false},
		{"gitlab wrong token", map[string]string{"X-Gitlab-Token": "nope"}, ProviderGitLab, true},
		{"no signature header", map[string]string{}, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := http.Header{}
			for k, v := range tt.headers {
				h.Set(k, v)
			}

			got, err := verify(h, body, secret)

			if (err != nil) != tt.wantErr {
				t.Fatalf("verify() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && got != tt.wantProvider {
				t.Errorf("provider = %q, want %q", got, tt.wantProvider)
			}
		})
	}
}

func TestVerifyRejectsEmptySecret(t *testing.T) {
	h := http.Header{}
	h.Set("X-Gitlab-Token", "")

	if _, err := verify(h, []byte("{}"), nil); err == nil {
		t.Fatal("verify() with an empty secret must fail, got nil")
	}
}
