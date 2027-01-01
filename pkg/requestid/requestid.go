// Package requestid implements the optional idempotency key ("request_id") of the calls that
// are not safe to send twice: the server derives the identity of what the call creates from the
// key, so a retry finds what the first call made instead of making it again.
package requestid

import (
	"crypto/sha256"
	"encoding/binary"
	"math/big"
	"strings"

	"github.com/google/uuid"
)

// MaxLength bounds a request_id.
const MaxLength = 128

const suffixLength = 10

// suffixSpace is 36^suffixLength, the number of distinct suffixes.
var suffixSpace = new(big.Int).Exp(big.NewInt(36), big.NewInt(suffixLength), nil)

// digest hashes parts, each length-prefixed, so moving a boundary between two
// parts gives a different value.
func digest(parts []string) []byte {
	h := sha256.New()
	for _, part := range parts {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(part)))
		h.Write(size[:])
		h.Write([]byte(part))
	}
	return h.Sum(nil)
}

// UUID derives the id of a row from parts, for resources keyed by UUID.
func UUID(parts ...string) string {
	return uuid.NewHash(sha256.New(), uuid.Nil, digest(parts), 8).String()
}

// Suffix derives the random-looking part of a workloadid identifier (10 characters of [a-z0-9])
// from parts. The same parts always give the same suffix.
func Suffix(parts ...string) string {
	n := new(big.Int).Mod(new(big.Int).SetBytes(digest(parts)), suffixSpace).Text(36)
	return strings.Repeat("0", suffixLength-len(n)) + n
}
