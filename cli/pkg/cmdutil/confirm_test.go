package cmdutil_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

func TestConfirm_YesFlagSkipsPromptAndReturnsTrue(t *testing.T) {
	// Arrange
	in := strings.NewReader("")
	out := &bytes.Buffer{}

	// Act
	ok, err := cmdutil.Confirm(in, out, true /* isTerminal */, true /* yes */, "Delete this?")

	// Assert
	if err != nil {
		t.Fatalf("Confirm: %v", err)
	}
	if !ok {
		t.Error("Confirm() = false, want true (--yes should skip the prompt)")
	}
	if out.Len() != 0 {
		t.Errorf("output = %q, want no prompt printed when --yes is set", out.String())
	}
}

func TestConfirm_NonTerminalWithoutYesRefusesWithError(t *testing.T) {
	// Arrange
	in := strings.NewReader("y\n")
	out := &bytes.Buffer{}

	// Act
	ok, err := cmdutil.Confirm(in, out, false /* isTerminal */, false /* yes */, "Delete this?")

	// Assert
	if ok {
		t.Error("Confirm() = true, want false (non-TTY without --yes must not proceed)")
	}
	if !errors.Is(err, cmdutil.ErrConfirmationRequired) {
		t.Fatalf("err = %v, want ErrConfirmationRequired", err)
	}
	if !strings.Contains(err.Error(), "--yes") {
		t.Errorf("err = %q, want it to name --yes", err)
	}
	if out.Len() != 0 {
		t.Errorf("output = %q, want no prompt printed", out.String())
	}
}

func TestConfirm_NonTerminalWithYesProceeds(t *testing.T) {
	// Arrange
	out := &bytes.Buffer{}

	// Act
	ok, err := cmdutil.Confirm(strings.NewReader(""), out, false, true, "Delete this?")

	// Assert
	if err != nil || !ok {
		t.Errorf("Confirm() = (%v, %v), want (true, nil)", ok, err)
	}
}

func TestConfirm_InteractiveYesResponseReturnsTrue(t *testing.T) {
	// Arrange
	in := strings.NewReader("y\n")
	out := &bytes.Buffer{}

	// Act
	ok, err := cmdutil.Confirm(in, out, true, false, "Delete this?")

	// Assert
	if err != nil {
		t.Fatalf("Confirm: %v", err)
	}
	if !ok {
		t.Error("Confirm() = false, want true for 'y' response")
	}
	if !strings.Contains(out.String(), "Delete this?") {
		t.Errorf("output = %q, want the prompt message", out.String())
	}
}

func TestConfirm_InteractiveNoResponseReturnsFalse(t *testing.T) {
	// Arrange
	in := strings.NewReader("n\n")
	out := &bytes.Buffer{}

	// Act
	ok, err := cmdutil.Confirm(in, out, true, false, "Delete this?")

	// Assert
	if err != nil {
		t.Fatalf("Confirm: %v", err)
	}
	if ok {
		t.Error("Confirm() = true, want false for 'n' response")
	}
}

func TestConfirm_InteractiveEmptyResponseDefaultsToFalse(t *testing.T) {
	// Arrange
	in := strings.NewReader("\n")
	out := &bytes.Buffer{}

	// Act
	ok, err := cmdutil.Confirm(in, out, true, false, "Delete this?")

	// Assert
	if err != nil {
		t.Fatalf("Confirm: %v", err)
	}
	if ok {
		t.Error("Confirm() = true, want false for empty response (default N)")
	}
}

func TestConfirm_InteractiveEOFReturnsFalse(t *testing.T) {
	// Arrange
	in := strings.NewReader("")
	out := &bytes.Buffer{}

	// Act
	ok, err := cmdutil.Confirm(in, out, true, false, "Delete this?")

	// Assert
	if err != nil {
		t.Fatalf("Confirm: %v", err)
	}
	if ok {
		t.Error("Confirm() = true, want false on EOF with no input")
	}
}

func TestConfirm_InteractiveResponseIsCaseInsensitive(t *testing.T) {
	// Arrange
	in := strings.NewReader("YES\n")
	out := &bytes.Buffer{}

	// Act
	ok, err := cmdutil.Confirm(in, out, true, false, "Delete this?")

	// Assert
	if err != nil {
		t.Fatalf("Confirm: %v", err)
	}
	if !ok {
		t.Error("Confirm() = false, want true for 'YES' response")
	}
}
