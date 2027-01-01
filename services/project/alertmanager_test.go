package project_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/services/project"
)

func TestAlertmanagerClient_Firing_ReadsActiveAlertsAndDropsTheWatchdog(t *testing.T) {
	// Arrange
	var gotQuery string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Path + "?" + r.URL.RawQuery
		_, _ = w.Write([]byte(`[
		 {"labels":{"alertname":"Watchdog","severity":"none"},"annotations":{},"startsAt":"2026-11-19T00:00:00Z"},
		 {"labels":{"alertname":"ProjectDeletionStuck","severity":"warning"},"annotations":{"summary":"stuck"},"startsAt":"2026-11-19T01:02:03Z"}]`))
	}))
	defer ts.Close()
	c := project.NewAlertmanagerClient(ts.URL, ts.Client())

	// Act
	alerts, err := c.Firing(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("Firing: %v", err)
	}
	if len(alerts) != 1 || alerts[0].Name != "ProjectDeletionStuck" || alerts[0].Severity != "warning" || alerts[0].Summary != "stuck" {
		t.Fatalf("alerts = %+v", alerts)
	}
	want := "/api/v2/alerts?active=true&inhibited=false&silenced=false"
	if gotQuery != want {
		t.Fatalf("request = %q, want %q", gotQuery, want)
	}
}

func TestAlertmanagerClient_Firing_FailsOnANon200Response(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer ts.Close()

	_, err := project.NewAlertmanagerClient(ts.URL, ts.Client()).Firing(context.Background())

	if err == nil {
		t.Fatal("want an error for a 500 response")
	}
}
