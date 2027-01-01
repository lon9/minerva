package platformevents

import (
	"context"
	"testing"
)

func TestValidSourceService(t *testing.T) {
	cases := map[string]bool{
		"project":       true,
		"iam-admin":     true,
		"Project":       false, // uppercase not allowed
		"":              false,
		"-leading-dash": false,
	}
	for name, want := range cases {
		if got := ValidSourceService(name); got != want {
			t.Errorf("ValidSourceService(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestConnectWithNoWorkerAddrReturnsDiscard(t *testing.T) {
	rec, shutdown, err := Connect(context.Background(), SenderConfig{SourceService: "project"})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if rec != Discard {
		t.Error("Connect with no WorkerAddr did not return Discard")
	}
	if err := shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
}

func TestConnectRejectsInvalidSourceService(t *testing.T) {
	_, _, err := Connect(context.Background(), SenderConfig{WorkerAddr: "127.0.0.1:9097", SourceService: "Not Valid"})
	if err == nil {
		t.Fatal("Connect with an invalid SourceService: want an error")
	}
}
