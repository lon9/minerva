// Package pagetoken implements the opaque page_token codec shared by the
// control plane's keyset-paginated List RPCs: a base64 encoding of the
// keyset position (an occurred_at timestamp plus a ULID id).
package pagetoken

import (
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/lon9/minerva/pkg/idfmt"
)

// ErrInvalid is returned for a page_token the caller did not encode with
// Encode (or a value that has been tampered with).
var ErrInvalid = errors.New("pagetoken: invalid page_token")

// Encode turns a keyset position (occurredAt, id) into an opaque page_token:
// occurredAt in Unix milliseconds (the practical precision of every backing
// store this codec is used with) and id.
func Encode(occurredAt time.Time, id string) string {
	raw := strconv.FormatInt(occurredAt.UnixMilli(), 10) + "." + id
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// Decode is Encode's inverse. The empty token decodes to the zero Time and
// id, meaning the first page. Anything that is not exactly what Encode
// produces, including an id that is not a ULID, is ErrInvalid.
//
// maxMillis bounds the decoded timestamp (in Unix milliseconds) when
// positive; a token decoding past it is ErrInvalid. Pass 0 for no upper
// bound.
func Decode(token string, maxMillis int64) (time.Time, string, error) {
	if token == "" {
		return time.Time{}, "", nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return time.Time{}, "", ErrInvalid
	}
	millis, id, ok := strings.Cut(string(raw), ".")
	if !ok || !idfmt.IsULID(id) {
		return time.Time{}, "", ErrInvalid
	}
	ms, err := strconv.ParseInt(millis, 10, 64)
	// The canonical-form check rejects what ParseInt tolerates but Encode
	// never writes ("+5", "007").
	if err != nil || strconv.FormatInt(ms, 10) != millis || ms < 0 || (maxMillis > 0 && ms > maxMillis) {
		return time.Time{}, "", ErrInvalid
	}
	return time.UnixMilli(ms).UTC(), id, nil
}

// EncodeName turns the last returned resource name into an opaque page_token,
// for List RPCs ordered by name (the Kubernetes-backed services).
func EncodeName(lastName string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(lastName))
}

// DecodeName is EncodeName's inverse. The empty token decodes to the empty
// name, meaning the first page. A token that is not valid base64 is ErrInvalid.
func DecodeName(token string) (string, error) {
	if token == "" {
		return "", nil
	}
	b, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return "", ErrInvalid
	}
	return string(b), nil
}
