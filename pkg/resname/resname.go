// Package resname validates the user-chosen name of a resource (ADR-0130): the
// identity `minerva plan`/`apply` match on. A name is a DNS-1035 label so it can
// also become the default hostname label of an Application or Function.
package resname

import (
	"errors"
	"regexp"
)

// MaxLength keeps `<name>-<6 hex>` within a 63-character DNS label.
const MaxLength = 40

// ErrInvalid marks a name that is not a DNS-1035 label of at most MaxLength characters.
var ErrInvalid = errors.New("name must be a DNS-1035 label of at most 40 characters")

// pattern starts with a letter so the hostname label is a valid DNS-1035 label.
var pattern = regexp.MustCompile(`^[a-z]([-a-z0-9]*[a-z0-9])?$`)

// Validate returns ErrInvalid unless name is a DNS-1035 label of at most MaxLength characters.
func Validate(name string) error {
	if len(name) > MaxLength || !pattern.MatchString(name) {
		return ErrInvalid
	}
	return nil
}
