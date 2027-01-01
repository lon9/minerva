// Package natsaccount builds the NATS operator-mode artifacts of the PubSub
// Service (pubsub-service-design.md 4, 5): validated Topic/Subscription names,
// the least-privilege permission templates of the data-plane roles, and the
// Account and user JWTs. Everything here is deterministic and free of I/O apart
// from the Signer's key store, so the cross-boundary guarantees are table-tested.
package natsaccount

import (
	"errors"
	"fmt"
)

// MaxNameLen is the longest Topic or Subscription name, the DNS label limit.
const MaxNameLen = 63

// ErrInvalidName is returned for a Topic or Subscription name that is not safe
// to embed in a subject, Stream name or Consumer name.
var ErrInvalidName = errors.New("natsaccount: invalid name")

// ValidateName accepts 1-63 lowercase ASCII letters, digits and hyphens that
// start with a letter and do not end with a hyphen. The set deliberately
// excludes the subject token separator (.), the wildcards (* >), whitespace,
// control characters and everything non-ASCII, so a name can never widen a
// permission pattern or address another resource.
func ValidateName(name string) error {
	if len(name) == 0 || len(name) > MaxNameLen {
		return fmt.Errorf("%w: length must be 1-%d", ErrInvalidName, MaxNameLen)
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z':
		case (c >= '0' && c <= '9' || c == '-') && i > 0:
		default:
			return fmt.Errorf("%w: only lowercase letters, digits and hyphens are allowed and the name must start with a letter", ErrInvalidName)
		}
	}
	if name[len(name)-1] == '-' {
		return fmt.Errorf("%w: must not end with a hyphen", ErrInvalidName)
	}
	return nil
}
