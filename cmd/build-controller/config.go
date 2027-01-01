package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/lon9/minerva/pkg/clusterarch"
	"github.com/lon9/minerva/services/build"
)

// loadBuildControllerConfig builds the Build Pod wiring from environment
// variables. Nothing has a default: a wrong image would run unreviewed code
// inside tenant builds, so startup fails and names the missing variable.
func loadBuildControllerConfig(getenv func(string) string) (build.ReconcilerConfig, error) {
	var cfg build.ReconcilerConfig
	if cfg.Arch = getenv("BUILD_CONTROLLER_ARCH"); cfg.Arch == "" {
		cfg.Arch = clusterarch.AMD64
	}
	required := map[string]*string{
		"BUILD_CONTROLLER_REGISTRY_HOST":  &cfg.RegistryHost,
		"BUILD_CONTROLLER_BUILDKIT_IMAGE": &cfg.BuildKitImage,
		"BUILD_CONTROLLER_GIT_IMAGE":      &cfg.GitImage,
		"BUILD_CONTROLLER_PUSH_IMAGE":     &cfg.PushImage,
	}
	if clusterarch.SupportsBuildpacks(cfg.Arch) {
		required["BUILD_CONTROLLER_BUILDPACKS_IMAGE"] = &cfg.BuildpacksImage
		// <registry host>/<repo>:<tag>, e.g. index.docker.io/paketobuildpacks/run-jammy-base:latest
		required["BUILD_CONTROLLER_BUILDPACKS_RUN_IMAGE"] = &cfg.BuildpacksRunImage
	}
	for key, dst := range required {
		if *dst = getenv(key); *dst == "" {
			return build.ReconcilerConfig{}, fmt.Errorf("%s is required", key)
		}
	}
	var err error
	// A values file shared between clusters may set the function builder; an
	// arm64 cluster cannot use it.
	if clusterarch.SupportsBuildpacks(cfg.Arch) {
		if cfg.FunctionBuildpacks, err = loadFunctionBuildpacks(getenv); err != nil {
			return build.ReconcilerConfig{}, err
		}
	}
	host, err := build.NormalizeRegistryHost(cfg.RegistryHost)
	if err != nil {
		return build.ReconcilerConfig{}, fmt.Errorf("BUILD_CONTROLLER_REGISTRY_HOST: %w", err)
	}
	cfg.RegistryHost = host
	if cfg.RegistryPlainHTTP, err = parsePlainHTTP(getenv); err != nil {
		return build.ReconcilerConfig{}, err
	}
	if cfg.BuildRequests, err = parseResourceList(getenv, "BUILD_CONTROLLER_POD_REQUESTS"); err != nil {
		return build.ReconcilerConfig{}, err
	}
	if cfg.BuildLimits, err = parseResourceList(getenv, "BUILD_CONTROLLER_POD_LIMITS"); err != nil {
		return build.ReconcilerConfig{}, err
	}
	if cfg.DefaultTimeout, err = parseTimeout(getenv, "BUILD_CONTROLLER_TIMEOUT_DEFAULT"); err != nil {
		return build.ReconcilerConfig{}, err
	}
	if cfg.MaxTimeout, err = parseTimeout(getenv, "BUILD_CONTROLLER_TIMEOUT_MAX"); err != nil {
		return build.ReconcilerConfig{}, err
	}
	// TTL deletion must not run without the Build finalizer removing the pushed
	// tag (ADR-0083), or expired Builds leak it. So unset means ADR-0083's 7
	// days only when tag cleanup is configured, and off otherwise.
	if cfg.UnreferencedTTL, err = parseTimeout(getenv, "BUILD_CONTROLLER_UNREFERENCED_TTL"); err != nil {
		return build.ReconcilerConfig{}, err
	}
	if cfg.UnreferencedTTL == 0 && getenv("BUILD_CONTROLLER_REGISTRY_ADMIN_ADDR") != "" {
		cfg.UnreferencedTTL = defaultUnreferencedTTL
	}
	if cfg.ConcurrencyPerEnv, err = parsePositiveInt(getenv, "BUILD_CONTROLLER_CONCURRENCY_PER_ENV"); err != nil {
		return build.ReconcilerConfig{}, err
	}
	if cfg.ConcurrencyGlobal, err = parsePositiveInt(getenv, "BUILD_CONTROLLER_CONCURRENCY_GLOBAL"); err != nil {
		return build.ReconcilerConfig{}, err
	}
	return cfg, cfg.Validate()
}

// loadFunctionBuildpacks reads the optional Functions builder (buildpacksProfile
// function). Unset means none (zero value); a partial setting is an error so a
// typo cannot leave function builds running on the wrong lifecycle user.
func loadFunctionBuildpacks(getenv func(string) string) (build.BuildpacksProfileConfig, error) {
	var p build.BuildpacksProfileConfig
	const prefix = "BUILD_CONTROLLER_FUNCTION_BUILDPACKS_"
	ids := map[string]*int64{prefix + "UID": &p.UID, prefix + "GID": &p.GID}
	var set int
	var missing []string
	for _, f := range []struct {
		key string
		dst *string
	}{{prefix + "IMAGE", &p.Image}, {prefix + "RUN_IMAGE", &p.RunImage}} {
		if *f.dst = getenv(f.key); *f.dst != "" {
			set++
		} else {
			missing = append(missing, f.key)
		}
	}
	for key, dst := range ids {
		raw := getenv(key)
		if raw == "" {
			missing = append(missing, key)
			continue
		}
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n <= 0 {
			return build.BuildpacksProfileConfig{}, fmt.Errorf("%s: %q must be a positive integer", key, raw)
		}
		*dst = n
		set++
	}
	switch set {
	case 0:
		return build.BuildpacksProfileConfig{}, nil
	case 4:
		return p, nil
	}
	sort.Strings(missing)
	return build.BuildpacksProfileConfig{}, fmt.Errorf("function buildpacks settings are all-or-nothing: %s is required", strings.Join(missing, ", "))
}

// loadRegistryTokenClient builds the push-credential issuer (ADR-0069) from
// the registry token endpoint settings. Unset means disabled (nil), which
// leaves the push container unauthenticated; a partial setting is an error so
// a typo cannot silently turn pushes off.
func loadRegistryTokenClient(getenv func(string) string) (*build.RegistryTokenClient, error) {
	client := &build.RegistryTokenClient{}
	fields := []struct {
		key string
		dst *string
	}{
		{"BUILD_CONTROLLER_REGISTRY_TOKEN_URL", &client.TokenURL},
		{"BUILD_CONTROLLER_REGISTRY_TOKEN_SERVICE", &client.Service},
		{"BUILD_CONTROLLER_REGISTRY_CLIENT_ID", &client.ClientID},
		{"BUILD_CONTROLLER_REGISTRY_CLIENT_SECRET", &client.ClientSecret},
	}
	var set int
	var missing []string
	for _, f := range fields {
		if *f.dst = getenv(f.key); *f.dst != "" {
			set++
		} else {
			missing = append(missing, f.key)
		}
	}
	switch set {
	case 0:
		return nil, nil
	case len(fields):
		return client, nil
	}
	return nil, fmt.Errorf("registry token settings are all-or-nothing: %s is required", strings.Join(missing, ", "))
}

// parsePositiveInt reads an optional positive integer; unset means ADR-0083's value.
func parsePositiveInt(getenv func(string) string, key string) (int, error) {
	raw := getenv(key)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s: %q must be a positive integer", key, raw)
	}
	return n, nil
}

// defaultUnreferencedTTL is ADR-0083's retention for a finished, unreferenced Build.
const defaultUnreferencedTTL = 7 * 24 * time.Hour

// parseTimeout reads an optional positive duration; unset means ADR-0083's value.
func parseTimeout(getenv func(string) string, key string) (time.Duration, error) {
	raw := getenv(key)
	if raw == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s: %q must be a positive duration such as 30m", key, raw)
	}
	return d, nil
}

// parseResourceList reads an optional "name=quantity,name=quantity" variable;
// unset means the platform defaults apply.
func parseResourceList(getenv func(string) string, key string) (corev1.ResourceList, error) {
	raw := getenv(key)
	if raw == "" {
		return nil, nil
	}
	list := corev1.ResourceList{}
	for pair := range strings.SplitSeq(raw, ",") {
		name, value, ok := strings.Cut(pair, "=")
		if !ok || name == "" {
			return nil, fmt.Errorf("%s: %q is not name=quantity", key, pair)
		}
		q, err := resource.ParseQuantity(value)
		if err != nil {
			return nil, fmt.Errorf("%s: %q: %w", key, pair, err)
		}
		list[corev1.ResourceName(name)] = q
	}
	return list, nil
}

// loadDigestResolver builds the ADR-0088 external-image resolver from
// PLATFORM_ALLOWED_IMAGE_REGISTRIES (the same variable build-admin validates
// CreateBuild with). Unset means no resolver: references are recorded as given.
func loadDigestResolver(getenv func(string) string) (*build.RegistryDigestResolver, error) {
	allowed := map[string]struct{}{}
	for raw := range strings.SplitSeq(getenv("PLATFORM_ALLOWED_IMAGE_REGISTRIES"), ",") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		host, err := build.NormalizeRegistryHost(raw)
		if err != nil {
			return nil, fmt.Errorf("build-controller: invalid PLATFORM_ALLOWED_IMAGE_REGISTRIES entry %q: %w", raw, err)
		}
		allowed[host] = struct{}{}
	}
	if len(allowed) == 0 {
		return nil, nil
	}
	return &build.RegistryDigestResolver{Allowed: allowed}, nil
}

// loadOwnDigestResolver builds the resolver for existing images on the platform
// registry (ADR-0088). It reuses the registry token client's credentials for a
// pull token, so without them (nil) there is no resolver and such references
// are recorded as given. BUILD_CONTROLLER_REGISTRY_PLAIN_HTTP is for a
// development registry without TLS.
func loadOwnDigestResolver(getenv func(string) string, registryHost string, tokens *build.RegistryTokenClient) (*build.OwnRegistryDigestResolver, error) {
	if tokens == nil {
		return nil, nil
	}
	plain, err := parsePlainHTTP(getenv)
	if err != nil {
		return nil, err
	}
	return &build.OwnRegistryDigestResolver{Host: registryHost, Tokens: tokens, PlainHTTP: plain}, nil
}

// parsePlainHTTP reads BUILD_CONTROLLER_REGISTRY_PLAIN_HTTP, shared by the push
// container and the digest resolver so both speak the same scheme to the registry.
func parsePlainHTTP(getenv func(string) string) (bool, error) {
	raw := getenv("BUILD_CONTROLLER_REGISTRY_PLAIN_HTTP")
	if raw == "" {
		return false, nil
	}
	plain, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("BUILD_CONTROLLER_REGISTRY_PLAIN_HTTP: %q must be a boolean", raw)
	}
	return plain, nil
}
