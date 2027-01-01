package ingestreject_test

import (
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/ingestreject"
)

func TestNewSetsReasonAndFormatsDetail(t *testing.T) {
	r := ingestreject.New("invalid_id", "%s must be a %d-character ULID", "id", 26)

	if r.Reason != "invalid_id" {
		t.Errorf("Reason = %q, want %q", r.Reason, "invalid_id")
	}
	if want := "id must be a 26-character ULID"; r.Detail != want {
		t.Errorf("Detail = %q, want %q", r.Detail, want)
	}
}

func TestErrorJoinsReasonAndDetail(t *testing.T) {
	r := ingestreject.New("missing_field", "project_id is required")

	if want := "missing_field: project_id is required"; r.Error() != want {
		t.Errorf("Error() = %q, want %q", r.Error(), want)
	}
}

func TestErrorsAsMatchesRejection(t *testing.T) {
	var err error = ingestreject.New("invalid_enum", "outcome %d is not valid", 7)

	var rej *ingestreject.Rejection
	if !errors.As(err, &rej) {
		t.Fatalf("errors.As(%v, &rej) = false, want true", err)
	}
	if rej.Reason != "invalid_enum" {
		t.Errorf("Reason = %q, want %q", rej.Reason, "invalid_enum")
	}
}
