package notification

import (
	"errors"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/lon9/minerva/pkg/safehttp"
)

// Destination channels (ADR-0135). EMAIL is reserved on the wire only.
const (
	channelSlack   = "SLACK"
	channelDiscord = "DISCORD"

	fingerprintLen = 4
)

// channelRule is the fixed shape of a webhook URL the channel accepts. Hosts are
// pinned (ADR-0135 Decision 5) so a Project cannot aim the sender at an arbitrary
// address, whatever safehttp would also refuse at connect time.
type channelRule struct {
	hosts      []string
	pathPrefix string
}

var channelRules = map[string]channelRule{
	channelSlack:   {hosts: []string{"hooks.slack.com"}, pathPrefix: "/services/"},
	channelDiscord: {hosts: []string{"discord.com", "discordapp.com"}, pathPrefix: "/api/webhooks/"},
}

// webhookURL is a validated webhook URL and the non-secret parts derived from it.
type webhookURL struct {
	URL         string
	Host        string
	Fingerprint string // "…" plus the last fingerprintLen characters
}

// parseWebhookURL validates raw for channel. Errors never contain raw: it is a
// secret (ADR-0135 Decision 4).
func parseWebhookURL(channel, raw string) (webhookURL, error) {
	rule, ok := channelRules[channel]
	if !ok {
		return webhookURL{}, errors.New("notification: channel must be SLACK or DISCORD")
	}
	if raw == "" {
		return webhookURL{}, errors.New("notification: webhook_url is required")
	}
	u, err := safehttp.CheckURL(raw, false)
	if err != nil {
		return webhookURL{}, errors.New("notification: webhook_url must be a valid https URL")
	}
	if u.User != nil {
		return webhookURL{}, errors.New("notification: webhook_url must not contain userinfo")
	}
	if u.Port() != "" {
		return webhookURL{}, errors.New("notification: webhook_url must not set a port")
	}
	if !hostAllowed(u, rule.hosts) {
		return webhookURL{}, errors.New("notification: webhook_url host is not allowed for this channel")
	}
	if !strings.HasPrefix(u.Path, rule.pathPrefix) || len(u.Path) == len(rule.pathPrefix) {
		return webhookURL{}, errors.New("notification: webhook_url path is not a webhook path for this channel")
	}
	return webhookURL{URL: raw, Host: u.Hostname(), Fingerprint: fingerprint(u)}, nil
}

func hostAllowed(u *url.URL, hosts []string) bool {
	h := strings.ToLower(u.Hostname())
	for _, allowed := range hosts {
		if h == allowed {
			return true
		}
	}
	return false
}

// fingerprint is "…" and the last characters of the path, enough for an owner to
// tell two webhooks apart without revealing the token.
func fingerprint(u *url.URL) string {
	p := u.Path
	runes := []rune(p)
	n := fingerprintLen
	if len(runes) < n || !utf8.ValidString(p) {
		n = len(runes)
	}
	return "…" + string(runes[len(runes)-n:])
}
