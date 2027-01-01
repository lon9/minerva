package hydralogin_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

func TestHydraClient_GetConsentRequest_returnsTheClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"requested_scope":["mcp:read"],"client":{"client_name":"MCP Adapter","audience":["minerva-mcp"]}}`))
	}))
	defer srv.Close()

	consent, err := (&hydralogin.HydraClient{AdminURL: srv.URL}).GetConsentRequest(context.Background(), "c")

	if err != nil {
		t.Fatalf("GetConsentRequest: %v", err)
	}
	want := hydralogin.ConsentRequest{RequestedScope: []string{"mcp:read"}, ClientName: "MCP Adapter", ClientAudience: []string{"minerva-mcp"}}
	if !reflect.DeepEqual(consent, want) {
		t.Errorf("consent = %+v, want %+v", consent, want)
	}
}

func TestHydraClient_GetConsentRequest_returnsSubjectAndRedirectURI(t *testing.T) {
	cases := map[string]struct {
		requestURL string
		want       []string
	}{
		"the one the request asks for": {
			"https://m.example/oauth2/auth?client_id=c&redirect_uri=http%3A%2F%2F127.0.0.1%3A6666%2Fcb",
			[]string{"http://127.0.0.1:6666/cb"},
		},
		"the registered ones when the request names none": {
			"https://m.example/oauth2/auth?client_id=c",
			[]string{"http://127.0.0.1:5555/cb"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"subject": "user-1", "request_url": tc.requestURL,
					"client": map[string]any{"client_id": "c", "redirect_uris": []string{"http://127.0.0.1:5555/cb"}},
				})
			}))
			defer srv.Close()

			consent, err := (&hydralogin.HydraClient{AdminURL: srv.URL}).GetConsentRequest(context.Background(), "c")

			if err != nil {
				t.Fatalf("GetConsentRequest: %v", err)
			}
			if consent.Subject != "user-1" || consent.ClientID != "c" || !reflect.DeepEqual(consent.RedirectURIs, tc.want) {
				t.Errorf("consent = %+v, want subject user-1, client c, redirect %v", consent, tc.want)
			}
		})
	}
}
