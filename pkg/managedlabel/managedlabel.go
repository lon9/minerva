// Package managedlabel validates the labels of a resource (ADR-0130 decision
// 16). The only label a caller may set is the reserved Key: it records which
// `minerva apply` manager owns the resource, and `apply --prune` deletes only
// resources that carry its own manager value. Free-form labels are not
// supported yet.
package managedlabel

import (
	"errors"
	"fmt"
	"maps"
	"regexp"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/pkg/fieldmask"
)

// Key is the one label key a resource accepts. It matches the internal
// `paas.dev/...` labels, and is a valid Kubernetes label key, so a resource
// stored as a CRD carries it in metadata.labels as is.
const Key = "paas.dev/managed-by"

// MaxValueLength is the Kubernetes label value limit.
const MaxValueLength = 63

// ErrInvalid marks labels that hold a key other than Key, or a Key whose value
// is not a non-empty Kubernetes label value.
var ErrInvalid = errors.New("labels may only set " + Key + " to a label value of 1 to 63 characters")

// ErrInvalidMask marks an update_mask that names anything but labels, for the
// Update RPCs that change nothing else (UpdateCustomDomain, UpdateBucket).
var ErrInvalidMask = errors.New(`update_mask must name only "labels"`)

var valuePattern = regexp.MustCompile(`^[A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?$`)

// Validate returns an error wrapping ErrInvalid unless labels is empty or holds
// only Key with a valid value.
func Validate(labels map[string]string) error {
	for k, v := range labels {
		if k != Key {
			return fmt.Errorf("%w: unsupported label %q", ErrInvalid, k)
		}
		if len(v) > MaxValueLength || !valuePattern.MatchString(v) {
			return fmt.Errorf("%w: invalid value for %s", ErrInvalid, Key)
		}
	}
	return nil
}

// Manager returns the manager recorded in labels, or "" when the resource is
// not managed.
func Manager(labels map[string]string) string {
	return labels[Key]
}

// OrEmpty returns labels, or an empty map for nil, so a repository does not
// store the JSON value null for a resource without labels.
func OrEmpty(labels map[string]string) map[string]string {
	if labels == nil {
		return map[string]string{}
	}
	return labels
}

// Extract returns the reserved label of a Kubernetes object's labels, which
// also carry internal labels that must not reach the API. The result is empty,
// never nil, for an unmanaged object.
func Extract(objectLabels map[string]string) map[string]string {
	if v, ok := objectLabels[Key]; ok {
		return map[string]string{Key: v}
	}
	return map[string]string{}
}

// Merge returns a copy of objectLabels with the reserved label set to
// labels[Key], or removed when labels does not hold it. The other (internal)
// labels are kept; objectLabels is not modified.
func Merge(objectLabels, labels map[string]string) map[string]string {
	out := make(map[string]string, len(objectLabels)+1)
	maps.Copy(out, objectLabels)
	if v, ok := labels[Key]; ok {
		out[Key] = v
	} else {
		delete(out, Key)
	}
	return out
}

// RequireLabelsOnlyMask accepts an update_mask that names "labels" and nothing
// else, for a resource whose settings are fixed at creation. A wildcard is
// refused: it would also name the fields no caller may change.
func RequireLabelsOnlyMask(resource proto.Message, mask *fieldmaskpb.FieldMask) error {
	paths, err := fieldmask.Resolve(resource, mask)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidMask, err)
	}
	if len(paths) != 1 || paths[0] != "labels" {
		return fmt.Errorf("%w, got %v", ErrInvalidMask, paths)
	}
	return nil
}
