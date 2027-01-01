package notification

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/safehttp"
)

const (
	discordContentLimit = 2000
	slackTextLimit      = 3000
)

// mentionReplacer defuses the tokens that page a whole channel or a user, so a
// message built from event text cannot ping people it was not meant to.
var mentionReplacer = strings.NewReplacer(
	"@everyone", "@\u200beveryone",
	"@here", "@\u200bhere",
	"<!channel>", "<\u200b!channel>",
	"<!here>", "<\u200b!here>",
	"<!everyone>", "<\u200b!everyone>",
	"<@", "<\u200b@",
)

// webhookBody renders text as the JSON body the channel expects: Slack
// {"text": ...}, Discord {"content": ...} (ADR-0135 Decision 7).
func webhookBody(channel, text string) []byte {
	text = mentionReplacer.Replace(text)
	field, limit := "text", slackTextLimit
	if channel == channelDiscord {
		field, limit = "content", discordContentLimit
	}
	if r := []rune(text); len(r) > limit {
		text = string(r[:limit])
	}
	body, _ := json.Marshal(map[string]string{field: text})
	return body
}

// HTTPWebhookSender posts through an SSRF-safe client (pkg/safehttp).
type HTTPWebhookSender struct{ client *http.Client }

// NewHTTPWebhookSender wraps client. Production passes
// safehttp.New(Options{SameHostRedirectsOnly: true}).
func NewHTTPWebhookSender(client *http.Client) *HTTPWebhookSender {
	return &HTTPWebhookSender{client: client}
}

var _ WebhookSender = (*HTTPWebhookSender)(nil)

// Send posts text to webhookURL. The result carries the HTTP status and a
// fixed-vocabulary reason, never the URL, the receiver's body or the dial error
// (which can name the address).
func (s *HTTPWebhookSender) Send(ctx context.Context, channel, webhookURL, text string) SendResult {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(webhookBody(channel, text)))
	if err != nil {
		return SendResult{Error: "the stored webhook url is not usable"}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return SendResult{Error: "could not reach the destination"}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, safehttp.MaxResponseBytes))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return SendResult{HTTPStatus: resp.StatusCode, Delivered: true}
	}
	res := SendResult{HTTPStatus: resp.StatusCode, Error: fmt.Sprintf("the destination returned HTTP %d", resp.StatusCode)}
	if resp.StatusCode == http.StatusTooManyRequests {
		res.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
	}
	return res
}

// parseRetryAfter reads the delay-seconds form of Retry-After (what Slack and Discord send,
// Discord possibly fractional). Anything else yields zero, so the caller backs off normally.
func parseRetryAfter(v string) time.Duration {
	secs, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || secs <= 0 || secs > 24*3600 {
		return 0
	}
	return time.Duration(secs * float64(time.Second))
}
