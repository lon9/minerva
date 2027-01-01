package notification

import (
	"strings"
	"testing"
)

func TestParseWebhookURL(t *testing.T) {
	tests := []struct {
		name        string
		channel     string
		raw         string
		wantHost    string
		wantFPrint  string
		wantErrWord string
	}{
		{"slack ok", channelSlack, "https://hooks.slack.com/services/T000/B000/abcdWXYZ", "hooks.slack.com", "…WXYZ", ""},
		{"discord ok", channelDiscord, "https://discord.com/api/webhooks/123/tokenABCD", "discord.com", "…ABCD", ""},
		{"discordapp ok", channelDiscord, "https://discordapp.com/api/webhooks/123/tokenABCD", "discordapp.com", "…ABCD", ""},
		{"slack wrong host", channelSlack, "https://evil.example.com/services/T/B/x", "", "", "host"},
		{"slack discord host", channelSlack, "https://discord.com/api/webhooks/1/2", "", "", "host"},
		{"slack wrong path", channelSlack, "https://hooks.slack.com/other/x", "", "", "path"},
		{"discord wrong path", channelDiscord, "https://discord.com/login", "", "", "path"},
		{"http refused", channelSlack, "http://hooks.slack.com/services/T/B/x", "", "", "https"},
		{"userinfo refused", channelSlack, "https://u:p@hooks.slack.com/services/T/B/x", "", "", "valid https URL"},
		{"port refused", channelSlack, "https://hooks.slack.com:8443/services/T/B/x", "", "", "port"},
		{"lookalike host", channelSlack, "https://hooks.slack.com.evil.example/services/T/B/x", "", "", "host"},
		{"unknown channel", "EMAIL", "https://hooks.slack.com/services/T/B/x", "", "", "channel"},
		{"empty", channelSlack, "", "", "", "required"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseWebhookURL(tc.channel, tc.raw)
			if tc.wantErrWord != "" {
				if err == nil {
					t.Fatalf("want error containing %q, got %+v", tc.wantErrWord, got)
				}
				if !strings.Contains(err.Error(), tc.wantErrWord) {
					t.Errorf("error %q lacks %q", err, tc.wantErrWord)
				}
				if tc.raw != "" && strings.Contains(err.Error(), tc.raw) {
					t.Errorf("error leaks the URL: %q", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Host != tc.wantHost || got.Fingerprint != tc.wantFPrint {
				t.Errorf("got host=%q fingerprint=%q, want %q %q", got.Host, got.Fingerprint, tc.wantHost, tc.wantFPrint)
			}
			if got.URL != tc.raw {
				t.Errorf("URL changed: %q", got.URL)
			}
		})
	}
}
