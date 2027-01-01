package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProbe_SucceedsOnlyWhenCredentialsAreServed(t *testing.T) {
	cases := map[string]struct {
		status  int
		wantErr bool
	}{
		"credentials ready":  {http.StatusOK, false},
		"no credentials yet": {http.StatusServiceUnavailable, true},
		"unexpected status":  {http.StatusInternalServerError, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/credentials" {
					t.Errorf("path = %q, want /credentials", r.URL.Path)
				}
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()

			// Act
			err := probe(context.Background(), strings.TrimPrefix(srv.URL, "http://"))

			// Assert
			if (err != nil) != tc.wantErr {
				t.Errorf("probe err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestProbe_FailsWhenNothingListens(t *testing.T) {
	// Act
	err := probe(context.Background(), "127.0.0.1:1")

	// Assert
	if err == nil {
		t.Error("probe succeeded against a closed port")
	}
}
