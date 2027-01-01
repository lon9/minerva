package cmdutil

import (
	"fmt"
	"iter"
	"uuid"
)

// ResolveRef turns the <id> argument of a get/update/delete command into a
// resource id. A UUID is returned as is, without a round trip; anything else
// is taken for the resource's name and matched against list() client-side
// (resource names are DNS-1035 labels, so they never parse as a UUID).
// kind is the noun used in error messages. A name matching no resource, or
// more than one, is an error rather than a guess.
func ResolveRef[T any](kind, ref string, list func() iter.Seq2[T, error], idOf, nameOf func(T) string) (string, error) {
	if _, err := uuid.Parse(ref); err == nil {
		return ref, nil
	}
	items, err := Collect(list(), 0)
	if err != nil {
		return "", err
	}
	var id string
	for _, it := range items {
		if idOf(it) == ref {
			return ref, nil
		}
		if nameOf(it) != ref {
			continue
		}
		if id != "" {
			return "", fmt.Errorf("more than one %s is named %q; give its id instead", kind, ref)
		}
		id = idOf(it)
	}
	if id == "" {
		return "", fmt.Errorf("no %s named %q", kind, ref)
	}
	return id, nil
}
