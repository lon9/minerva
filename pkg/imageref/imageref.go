// Package imageref reads container image references the way the platform scopes them.
package imageref

import (
	"errors"
	"strings"

	"github.com/distribution/reference"
)

var (
	// ErrInvalid means the string is not an image reference.
	ErrInvalid = errors.New("not a valid image reference")
	// ErrNoProject means an image on the platform registry has no <project_id>/ part.
	ErrNoProject = errors.New("an image on the platform registry must be <project_id>/<repository>")
)

// OwnRegistryProject returns the project that owns an image on ownHost. onOwnHost is false for an
// image on another registry, and for every image when ownHost is empty. The reference is
// normalised first, so "Host/x" spellings containerd would treat alike are read alike.
func OwnRegistryProject(image, ownHost string) (projectID string, onOwnHost bool, err error) {
	if ownHost == "" {
		return "", false, nil
	}
	ref, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return "", false, ErrInvalid
	}
	if reference.Domain(ref) != ownHost {
		return "", false, nil
	}
	owner, _, found := strings.Cut(reference.Path(ref), "/")
	if !found || owner == "" {
		return "", true, ErrNoProject
	}
	return owner, true, nil
}
