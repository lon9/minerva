package cmdutil_test

import (
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

func TestFormatTime_NilReturnsEmptyString(t *testing.T) {
	// Act & Assert
	if got := cmdutil.FormatTime(nil); got != "" {
		t.Errorf("FormatTime(nil) = %q, want empty string", got)
	}
}

func TestFormatTime_FormatsAsRFC3339(t *testing.T) {
	// Arrange
	want := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	ts := timestamppb.New(want)

	// Act
	got := cmdutil.FormatTime(ts)

	// Assert
	if got != want.Format(time.RFC3339) {
		t.Errorf("FormatTime() = %q, want %q", got, want.Format(time.RFC3339))
	}
}
