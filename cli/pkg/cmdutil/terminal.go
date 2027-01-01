package cmdutil

import (
	"os"

	"golang.org/x/term"
)

// IsTerminal reports whether f is an interactive terminal, for deciding
// whether Confirm should prompt or auto-skip (design doc 7 章's "非TTY実行時
// (CI)はスキップ"). Production commands call IsTerminal(os.Stdin); Confirm
// itself takes the resulting bool directly so its tests don't depend on a
// real file descriptor.
func IsTerminal(f *os.File) bool {
	return term.IsTerminal(int(f.Fd()))
}
