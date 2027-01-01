// Command registry-credential-provider is a kubelet image credential provider
// plugin (KEP-4412, credentialprovider.kubelet.k8s.io/v1) for ADR-0132.
//
// The kubelet hands it the ServiceAccount token of the Pod being started. The
// plugin returns that token as the Basic password under the fixed username
// "project-agent-token"; containerd then presents it to the registry-admin
// /token endpoint, which has IAM derive the Project agent from it. No static
// pull credential exists on the node.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	apiVersion = "credentialprovider.kubelet.k8s.io/v1"

	// projectAgentUsername must equal registry.ProjectAgentUsername. It is
	// duplicated so the node binary stays free of server-side dependencies.
	projectAgentUsername = "project-agent-token"

	// cacheDuration is kept well under the Pod token's lifetime (about 1h).
	cacheDuration = "5m"
)

type request struct {
	Image               string `json:"image"`
	ServiceAccountToken string `json:"serviceAccountToken"`
}

type authConfig struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type response struct {
	APIVersion    string                `json:"apiVersion"`
	Kind          string                `json:"kind"`
	CacheKeyType  string                `json:"cacheKeyType"`
	CacheDuration string                `json:"cacheDuration"`
	Auth          map[string]authConfig `json:"auth"`
}

// serve reads one CredentialProviderRequest from in and writes the response to
// out. Errors never include the token.
func serve(in io.Reader, out io.Writer) error {
	var req request
	if err := json.NewDecoder(in).Decode(&req); err != nil {
		return fmt.Errorf("decode credential provider request: %w", err)
	}
	if req.ServiceAccountToken == "" {
		return errors.New("kubelet sent no serviceAccountToken: needs Kubernetes v1.34+ and tokenAttributes in CredentialProviderConfig")
	}
	host, ok := registryHost(req.Image)
	if !ok {
		return fmt.Errorf("image %q has no registry host", req.Image)
	}
	resp := response{
		APIVersion:    apiVersion,
		Kind:          "CredentialProviderResponse",
		CacheKeyType:  "Registry",
		CacheDuration: cacheDuration,
		Auth: map[string]authConfig{
			host: {Username: projectAgentUsername, Password: req.ServiceAccountToken},
		},
	}
	if err := json.NewEncoder(out).Encode(resp); err != nil {
		return fmt.Errorf("encode credential provider response: %w", err)
	}
	return nil
}

// registryHost returns the host[:port] of an image reference, following the
// container-runtime rule: the first path component is a host only if it holds
// a '.' or ':' or is "localhost".
func registryHost(image string) (string, bool) {
	first, _, found := strings.Cut(image, "/")
	if !found {
		return "", false
	}
	if strings.ContainsAny(first, ".:") || first == "localhost" {
		return first, true
	}
	return "", false
}
