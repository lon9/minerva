package platformevents

import (
	"testing"
	"unicode/utf8"
)

func TestEventSanitizedFixesInvalidUTF8(t *testing.T) {
	e := Event{Payload: "bad\xffbyte"}
	got := e.sanitized().Payload
	if got == e.Payload {
		t.Fatal("sanitized() did not change an invalid UTF-8 payload")
	}
	if !utf8.ValidString(got) {
		t.Fatalf("sanitized() = %q, still not valid UTF-8", got)
	}
}

func TestEventSanitizedLeavesValidUTF8Unchanged(t *testing.T) {
	e := Event{ID: "a", EventType: "project.created", Payload: `{"ok":true}`}
	if got := e.sanitized(); got != e {
		t.Fatalf("sanitized() = %+v, want unchanged %+v", got, e)
	}
}

func TestApproxSizeGrowsWithPayload(t *testing.T) {
	small := Event{ID: "a"}.approxSize()
	big := Event{ID: "a", Payload: "0123456789"}.approxSize()
	if big <= small {
		t.Fatalf("approxSize with payload = %d, want more than without (%d)", big, small)
	}
}

func TestValidProjectID(t *testing.T) {
	cases := map[string]bool{
		"00000000-0000-0000-0000-000000000000": true,
		"not-a-uuid":                           false,
		"":                                     false,
	}
	for id, want := range cases {
		if got := ValidProjectID(id); got != want {
			t.Errorf("ValidProjectID(%q) = %v, want %v", id, got, want)
		}
	}
}
