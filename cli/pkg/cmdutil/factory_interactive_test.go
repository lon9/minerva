package cmdutil_test

import (
	"bytes"
	"os"
	"testing"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
)

func TestFactory_IsInteractive_NonFileReaderReturnsFalse(t *testing.T) {
	// Arrange: a test's captured stdin is a bytes.Buffer, never a terminal.
	f := &cmdutil.Factory{IOStreams: cmdutil.IOStreams{In: &bytes.Buffer{}}}

	// Act & Assert
	if f.IsInteractive() {
		t.Error("IsInteractive() = true for a non-*os.File reader, want false")
	}
}

func TestFactory_IsInteractive_NonTerminalFileReturnsFalse(t *testing.T) {
	// Arrange: a real *os.File that is never a terminal.
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatalf("os.Open(DevNull): %v", err)
	}
	defer devNull.Close()
	f := &cmdutil.Factory{IOStreams: cmdutil.IOStreams{In: devNull}}

	// Act & Assert
	if f.IsInteractive() {
		t.Error("IsInteractive() = true for /dev/null, want false")
	}
}
