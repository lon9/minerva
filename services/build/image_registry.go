package build

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/distribution/reference"

	"github.com/lon9/minerva/pkg/imageref"
)

// ErrImageRegistryNotAllowed means an existing_image names a registry outside
// the operator's allow-list (ADR-0088). It is an invalid-argument failure whose
// message starts with the reason ImageRegistryNotAllowed.
var ErrImageRegistryNotAllowed = fmt.Errorf("%w: ImageRegistryNotAllowed", ErrInvalidArgument)

// registryHost is host or host:port: DNS labels and an optional numeric port,
// no scheme, path, userinfo or wildcard.
var registryHost = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*(:[0-9]{1,5})?$`)

// NormalizeRegistryHost lowercases and validates one allow-list entry.
func NormalizeRegistryHost(raw string) (string, error) {
	host := strings.ToLower(strings.TrimSpace(raw))
	if !registryHost.MatchString(host) {
		return "", errors.New("must be a registry host or host:port without scheme, path or wildcard")
	}
	return host, nil
}

// validateImageRegistry checks that an existing image's registry, as the
// runtime resolves it (docker.io for a bare "nginx:1"), is on the allow-list.
// An empty allow-list allows nothing: fail closed.
func validateImageRegistry(image string, allowed map[string]struct{}) error {
	ref, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return invalidArgument("source.existing_image is not a valid image reference")
	}
	domain := reference.Domain(ref)
	if _, ok := allowed[domain]; !ok {
		return registryNotAllowedError(domain, allowed)
	}
	return nil
}

// registryNotAllowedError names the rejected registry and the registries that
// are allowed, so the caller can pick a valid image without asking an operator.
func registryNotAllowedError(domain string, allowed map[string]struct{}) error {
	hosts := make([]string, 0, len(allowed))
	for h := range allowed {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	list := "none"
	if len(hosts) > 0 {
		list = strings.Join(hosts, ", ")
	}
	return fmt.Errorf("%w: registry %q is not in the platform's allowed image registries (allowed: %s)", ErrImageRegistryNotAllowed, domain, list)
}

// ErrSharedImageNotPinned means an existing_image on the platform registry
// names another project's repository by tag. Repositories there are
// "<project_id>/<repo>". Another project's image can only be used when its owner
// has shared it (ADR-0132), and then only pinned by digest: the build controller
// holds no pull right on that repository, so it cannot resolve a tag, and a
// tag that moves later would change a Release without a Build.
var ErrSharedImageNotPinned = fmt.Errorf("%w: an existing_image of another project on the platform registry must be pinned by digest (name@sha256:...)", ErrInvalidArgument)

// OwnRegistryImageProject returns the project that owns an image on ownHost
// (pkg/imageref), with this service's argument errors.
func OwnRegistryImageProject(image, ownHost string) (projectID string, onOwnHost bool, err error) {
	projectID, onOwnHost, err = imageref.OwnRegistryProject(image, ownHost)
	switch {
	case errors.Is(err, imageref.ErrInvalid):
		return "", false, invalidArgument("source.existing_image is not a valid image reference")
	case errors.Is(err, imageref.ErrNoProject):
		return "", true, invalidArgument("existing_image on the platform registry must be <project_id>/<repository>")
	}
	return projectID, onOwnHost, nil
}

// validateOwnRegistryScope accepts an image on ownHost that lives under
// "<projectID>/", or that belongs to another project and is pinned by digest.
// Whether the other project shared it is decided by IAM when the Build is
// created and by the registry when the image is pulled. Images on other
// registries, or any image when ownHost is unset, are not scoped.
func validateOwnRegistryScope(image, ownHost, projectID string) error {
	owner, onOwnHost, err := OwnRegistryImageProject(image, ownHost)
	if err != nil || !onOwnHost || owner == projectID {
		return err
	}
	ref, err := reference.ParseNormalizedNamed(image)
	if err != nil {
		return invalidArgument("source.existing_image is not a valid image reference")
	}
	if _, pinned := ref.(reference.Digested); !pinned {
		return ErrSharedImageNotPinned
	}
	return nil
}
