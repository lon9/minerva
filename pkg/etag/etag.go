// Package etag implements the optimistic-concurrency token of ADR-0130: a resource
// returns an etag, and Update requests carry it back. A mismatch means someone changed
// the resource since it was read, and the update is refused with ABORTED so the caller
// re-reads and re-plans. Callers must treat an etag as opaque; its format may change.
package etag

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"time"
)

// ErrMismatch marks an Update whose etag is not the resource's current one. Services
// map it to connect.CodeAborted.
var ErrMismatch = errors.New("etag mismatch: the resource was modified since it was read; read it again, then retry with the new etag")

// ErrRequired marks an Update that carried no etag. Services map it to
// connect.CodeInvalidArgument.
var ErrRequired = errors.New("etag is required: read the resource and send its etag as resource.etag")

// Check compares the etag a request carried with the resource's current one. An
// update is never unconditional: an empty provided etag is ErrRequired, because it
// would silently overwrite a change the caller has not seen.
func Check(current, provided string) error {
	switch provided {
	case "":
		return ErrRequired
	case current:
		return nil
	}
	return ErrMismatch
}

// FromTime builds the etag of a Postgres-backed resource from its updated_at, at the
// microsecond precision Postgres stores. Pair it with `UPDATE ... WHERE updated_at = $n`
// so the check and the write are one atomic statement.
func FromTime(updatedAt time.Time) string {
	return strconv.FormatInt(updatedAt.UnixMicro(), 10)
}

// FromResourceVersion builds the etag of a Kubernetes-backed resource from its
// resourceVersion. The version stays opaque: it is compared for equality only, never
// parsed or ordered.
func FromResourceVersion(resourceVersion string) string {
	return resourceVersion
}

// contentBytes is how much of the digest an etag keeps: enough that two different
// values of one resource do not collide.
const contentBytes = 16

// FromContent builds an etag from the values an Update can change, for a resource with
// no version of its own, or whose updated_at also moves on writes the caller did not
// make. Pass every updatable value, in a fixed order, as strings, bools, slices or maps
// (anything else that fails to encode panics). Pair it with a write conditional on the
// same values so the check and the write are one atomic statement. An etag that matches
// again after a change and a change back is correct: the caller's values are current.
func FromContent(values ...any) string {
	normalized := make([]any, len(values))
	for i, v := range values {
		// A store may return nil where an empty collection was written.
		rv := reflect.ValueOf(v)
		if (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Map) && rv.Len() == 0 {
			continue
		}
		normalized[i] = v
	}
	encoded, err := json.Marshal(normalized)
	if err != nil {
		panic("etag: " + err.Error())
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:contentBytes])
}
