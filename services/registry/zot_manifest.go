package registry

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
)

// Blob is a content-addressed object an image references, with its size.
type Blob struct {
	Digest string
	Size   int64
}

// manifestAccept lists the manifest media types ManifestBlobs understands.
const manifestAccept = "application/vnd.oci.image.manifest.v1+json, application/vnd.oci.image.index.v1+json, " +
	"application/vnd.docker.distribution.manifest.v2+json, application/vnd.docker.distribution.manifest.list.v2+json"

// maxManifestDepth bounds how deep an image index may nest, so a cyclic or
// hostile index cannot loop the usage scan.
const maxManifestDepth = 3

// digestPattern is an OCI sha256 digest, the only form zot stores here.
var digestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

type descriptor struct {
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

type manifestDoc struct {
	Config    *descriptor  `json:"config"`
	Layers    []descriptor `json:"layers"`
	Manifests []descriptor `json:"manifests"`
}

// ManifestBlobs returns the blobs the image at reference (a tag or digest)
// holds: its config and layers, or, for an image index, each child manifest and
// that child's blobs. Sizes come from the descriptors, so no blob is fetched.
func (c *ZotClient) ManifestBlobs(ctx context.Context, projectID, repository, reference string) ([]Blob, error) {
	if err := checkName(projectID, repository); err != nil {
		return nil, err
	}
	if !tagPattern.MatchString(reference) && !digestPattern.MatchString(reference) {
		return nil, fmt.Errorf("%w: bad manifest reference", ErrInvalidName)
	}
	return c.manifestBlobs(ctx, projectID+"/"+repository, reference, maxManifestDepth)
}

func (c *ZotClient) manifestBlobs(ctx context.Context, name, reference string, depth int) ([]Blob, error) {
	var doc manifestDoc
	status, _, err := c.doAccepting(ctx, http.MethodGet, "/v2/"+name+"/manifests/"+reference, nil,
		[]Access{{Type: scopeTypeRepository, Name: name, Actions: []string{ActionPull}}}, manifestAccept, &doc)
	if err != nil {
		return nil, err
	}
	switch status {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, ErrRepositoryNotFound
	default:
		return nil, fmt.Errorf("%w: manifest read answered %d", ErrZotUnavailable, status)
	}
	var blobs []Blob
	if doc.Config != nil {
		blobs = append(blobs, Blob(*doc.Config))
	}
	for _, l := range doc.Layers {
		blobs = append(blobs, Blob(l))
	}
	for _, child := range doc.Manifests {
		if depth <= 1 || !digestPattern.MatchString(child.Digest) {
			return nil, fmt.Errorf("%w: unusable image index child", ErrZotUnavailable)
		}
		blobs = append(blobs, Blob(child))
		childBlobs, err := c.manifestBlobs(ctx, name, child.Digest, depth-1)
		if err != nil {
			return nil, err
		}
		blobs = append(blobs, childBlobs...)
	}
	return blobs, nil
}
