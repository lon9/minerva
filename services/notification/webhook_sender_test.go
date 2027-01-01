package notification

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/safehttp"
)

func TestWebhookBody_UsesTheChannelsFieldAndNeutralisesMentions(t *testing.T) {
	tests := []struct {
		channel, field string
	}{{channelSlack, "text"}, {channelDiscord, "content"}}
	for _, tc := range tests {
		// Act
		raw := webhookBody(tc.channel, "hi @everyone and @here <!channel> <!here> <@U123>")
		var got map[string]string
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}

		// Assert
		text := got[tc.field]
		for _, bad := range []string{"@everyone", "@here", "<!channel>", "<!here>", "<@U123>"} {
			if strings.Contains(text, bad) {
				t.Errorf("%s: %q still contains %q", tc.channel, text, bad)
			}
		}
		if !strings.Contains(text, "hi") {
			t.Errorf("%s: text lost: %q", tc.channel, text)
		}
	}
}

func TestWebhookBody_TruncatesDiscordTo2000Characters(t *testing.T) {
	raw := webhookBody(channelDiscord, strings.Repeat("あ", 3000))
	var got map[string]string
	_ = json.Unmarshal(raw, &got)
	if n := len([]rune(got["content"])); n > 2000 {
		t.Errorf("content has %d characters", n)
	}
}

func TestHTTPWebhookSender_ReportsStatusWithoutTheURLOrTheResponseBody(t *testing.T) {
	// Arrange
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		if r.URL.Path == "/fail" {
			http.Error(w, "upstream says SECRETBODY", http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	sender := NewHTTPWebhookSender(safehttp.New(safehttp.Options{AllowInsecure: true, SameHostRedirectsOnly: true}))

	// Act
	ok := sender.Send(context.Background(), channelDiscord, srv.URL+"/ok/SECRETURL", "hello")
	bad := sender.Send(context.Background(), channelDiscord, srv.URL+"/fail", "hello")
	down := sender.Send(context.Background(), channelDiscord, "http://127.0.0.1:1/SECRETURL", "hello")

	// Assert
	if !ok.Delivered || ok.HTTPStatus != 204 {
		t.Errorf("ok = %+v", ok)
	}
	if bad.Delivered || bad.HTTPStatus != 404 || strings.Contains(bad.Error, "SECRETBODY") {
		t.Errorf("bad = %+v", bad)
	}
	if down.Delivered || down.HTTPStatus != 0 || down.Error == "" || strings.Contains(down.Error, "SECRETURL") || strings.Contains(down.Error, "127.0.0.1") {
		t.Errorf("down = %+v", down)
	}
	if !strings.Contains(string(gotBody), "hello") {
		t.Errorf("body = %s", gotBody)
	}
}
