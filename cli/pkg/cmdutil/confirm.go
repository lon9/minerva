package cmdutil

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

// ErrConfirmationRequired is returned by Confirm when stdin is not a terminal
// and --yes was not given.
var ErrConfirmationRequired = errors.New("confirmation required: stdin is not a terminal; pass --yes to proceed")

// Confirm prompts for confirmation before a destructive operation (design
// doc 7 章). It returns true without prompting when yes is set (--yes/-y).
// When isTerminal is false (piped stdin, CI) and yes is not set it refuses
// with ErrConfirmationRequired instead of proceeding, so a script that
// forgot --yes cannot delete anything (DES-18). Detecting isTerminal from
// the real stdin fd is the caller's job (IsTerminal), since it depends on a
// concrete *os.File that tests can't substitute. Any interactive response other than "y"/"yes"
// (case-insensitive), including an empty line or EOF, is treated as "no".
func Confirm(in io.Reader, out io.Writer, isTerminal, yes bool, message string) (bool, error) {
	if yes {
		return true, nil
	}
	if !isTerminal {
		return false, ErrConfirmationRequired
	}

	fmt.Fprintf(out, "%s [y/N]: ", message)
	scanner := bufio.NewScanner(in)
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			return false, fmt.Errorf("cmdutil: read confirmation: %w", err)
		}
		return false, nil
	}
	response := strings.ToLower(strings.TrimSpace(scanner.Text()))
	return response == "y" || response == "yes", nil
}
