package webhook

import (
	"net/http"
	"testing"
)

const sha1Hex = "0123456789abcdef0123456789abcdef01234567"

func TestParsePush(t *testing.T) {
	tests := []struct {
		name     string
		provider Provider
		event    string
		body     string
		want     push
		wantErr  bool
	}{
		{"github push", ProviderGitHub, "push", `{"ref":"refs/heads/main","after":"` + sha1Hex + `"}`, push{Branch: "main", Commit: sha1Hex}, false},
		{"github branch with slash", ProviderGitHub, "push", `{"ref":"refs/heads/feat/x","after":"` + sha1Hex + `"}`, push{Branch: "feat/x", Commit: sha1Hex}, false},
		{"github tag is ignored", ProviderGitHub, "push", `{"ref":"refs/tags/v1","after":"` + sha1Hex + `"}`, push{Ignored: true}, false},
		{"all-zero after is ignored even when deleted is absent", ProviderGitHub, "push", `{"ref":"refs/heads/main","after":"0000000000000000000000000000000000000000"}`, push{Ignored: true}, false},
		{"all-zero sha256 after is ignored even when deleted is absent", ProviderGitHub, "push", `{"ref":"refs/heads/main","after":"0000000000000000000000000000000000000000000000000000000000000000"}`, push{Ignored: true}, false},
		{"github branch delete is ignored", ProviderGitHub, "push", `{"ref":"refs/heads/main","after":"0000000000000000000000000000000000000000","deleted":true}`, push{Ignored: true}, false},
		{"github ping is ignored", ProviderGitHub, "ping", `{"zen":"x"}`, push{Ignored: true}, false},
		{"gitlab push", ProviderGitLab, "Push Hook", `{"ref":"refs/heads/main","checkout_sha":"` + sha1Hex + `"}`, push{Branch: "main", Commit: sha1Hex}, false},
		{"gitlab tag push is ignored", ProviderGitLab, "Tag Push Hook", `{"ref":"refs/tags/v1","checkout_sha":"` + sha1Hex + `"}`, push{Ignored: true}, false},
		{"gitlab branch delete has null checkout_sha", ProviderGitLab, "Push Hook", `{"ref":"refs/heads/main","checkout_sha":null}`, push{Ignored: true}, false},
		{"malformed json", ProviderGitHub, "push", `{`, push{}, true},
		{"commit is not a sha", ProviderGitHub, "push", `{"ref":"refs/heads/main","after":"--upload-pack=x"}`, push{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := http.Header{}
			if tt.provider == ProviderGitHub {
				h.Set("X-GitHub-Event", tt.event)
			} else {
				h.Set("X-Gitlab-Event", tt.event)
			}

			got, err := parsePush(tt.provider, h, []byte(tt.body))

			if (err != nil) != tt.wantErr {
				t.Fatalf("parsePush() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && got != tt.want {
				t.Errorf("parsePush() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
