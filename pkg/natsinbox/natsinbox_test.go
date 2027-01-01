package natsinbox_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/natsinbox"
)

func TestPrefixNamespacesInboxByUserKey(t *testing.T) {
	// Arrange
	key := "UABC"

	// Act
	got := natsinbox.Prefix(key)

	// Assert
	if want := "_INBOX.UABC"; got != want {
		t.Fatalf("Prefix(%q) = %q, want %q", key, got, want)
	}
}
