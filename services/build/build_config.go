package build

import (
	"errors"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/clusterarch"
)

// ReconcilerConfig is the platform wiring build-controller needs. Every field is
// required so a misconfigured image never silently falls back to a default.
type ReconcilerConfig struct {
	// PushCredentials makes the Pod mount and wait for the per-Build push
	// Secret. The reconciler sets it from whether a PushTokenIssuer exists;
	// without an issuer nobody creates the Secret, so waiting would hang.
	PushCredentials bool

	// Arch is the architecture of the cluster the build Pods run on
	// (pkg/clusterarch); empty means amd64. Buildpacks has amd64 builders only,
	// so on arm64 its images are not required and its Builds are refused.
	Arch string

	// RegistryHost is the platform registry the push container writes to.
	RegistryHost string
	// RegistryPlainHTTP makes the push container speak http to RegistryHost, for
	// a development registry without TLS. Never set it in production.
	RegistryPlainHTTP bool
	// BuildKitImage is the rootless BuildKit image (moby/buildkit:<tag>-rootless).
	BuildKitImage string
	// BuildpacksImage is a Paketo-style builder image that ships /cnb/lifecycle/creator.
	BuildpacksImage string
	// BuildpacksRunImage is the run image the exported app image is based on,
	// as "<registry host>/<repo>:<tag>". -layout cannot pull it, so an init
	// container stages it into the layout dir; the host and tag map onto the
	// layout path and a digest reference is not supported yet.
	BuildpacksRunImage string
	// FunctionBuildpacks is the builder for Builds with buildpacksProfile
	// function (Google Cloud Buildpacks, a different CNB user and run image).
	// The zero value means none is configured and such Builds are refused.
	FunctionBuildpacks BuildpacksProfileConfig
	// GitImage runs `git clone`.
	GitImage string
	// PushImage runs `crane push` and needs a shell for the termination message.
	PushImage string
	// BuildRequests and BuildLimits override the build step's resources
	// (ADR-0083 defaults when nil). Clone and push keep their fixed bounds.
	BuildRequests corev1.ResourceList
	BuildLimits   corev1.ResourceList
	// DefaultTimeout applies to a Build that sets no timeoutSeconds and
	// MaxTimeout caps every Build Pod's deadline; zero means ADR-0083's 30 and
	// 60 minutes.
	DefaultTimeout time.Duration
	MaxTimeout     time.Duration
	// UnreferencedTTL is how long a finished Build no Release references is
	// kept (ADR-0083: 7 days). Zero disables deletion.
	UnreferencedTTL time.Duration
	// ConcurrencyPerEnv and ConcurrencyGlobal cap Build Pods running at once in
	// one Environment and in the whole cluster; zero means ADR-0083's 2 and 10.
	ConcurrencyPerEnv int
	ConcurrencyGlobal int
}

// BuildpacksProfileConfig describes one Buildpacks builder: its lifecycle
// image, the run image it exports onto, and the uid/gid the lifecycle refuses
// to run without.
type BuildpacksProfileConfig struct {
	Image    string
	RunImage string
	UID      int64
	GID      int64
}

func (p BuildpacksProfileConfig) isZero() bool { return p == BuildpacksProfileConfig{} }

func (p BuildpacksProfileConfig) validate(name string) error {
	if p.Image == "" || p.RunImage == "" || p.UID <= 0 || p.GID <= 0 {
		return fmt.Errorf("build: %s buildpacks needs image, run image, uid and gid together", name)
	}
	_, err := runImageLayoutPath(p.RunImage)
	return err
}

// buildpacksProfile resolves the builder a Build runs on: the default one, or
// the configured profile. It returns false when the profile is not configured.
func (c ReconcilerConfig) buildpacksProfile(profile paasv1beta1.BuildpacksProfile) (BuildpacksProfileConfig, bool) {
	switch profile {
	case "":
		return BuildpacksProfileConfig{Image: c.BuildpacksImage, RunImage: c.BuildpacksRunImage, UID: cnbUID, GID: cnbGID}, true
	case paasv1beta1.BuildpacksProfileFunction:
		return c.FunctionBuildpacks, !c.FunctionBuildpacks.isZero()
	}
	return BuildpacksProfileConfig{}, false
}

// timeouts resolves the configured default and maximum against ADR-0083's values.
func (c ReconcilerConfig) timeouts() (def, max time.Duration) {
	def, max = c.DefaultTimeout, c.MaxTimeout
	if max == 0 {
		max = defaultMaxTimeout
	}
	if def == 0 {
		def = min(defaultTimeout, max)
	}
	return def, max
}

// Validate rejects a config with any field empty.
func (c ReconcilerConfig) Validate() error {
	if c.Arch != "" && !clusterarch.Valid(c.Arch) {
		return fmt.Errorf("build: arch %q must be amd64 or arm64", c.Arch)
	}
	for name, v := range map[string]string{
		"registry host":  c.RegistryHost,
		"buildkit image": c.BuildKitImage,
		"git image":      c.GitImage,
		"push image":     c.PushImage,
	} {
		if v == "" {
			return fmt.Errorf("build: %s is required", name)
		}
	}
	if err := c.validateBuildpacks(); err != nil {
		return err
	}
	if c.DefaultTimeout < 0 || c.MaxTimeout < 0 {
		return errors.New("build: timeouts must not be negative")
	}
	if def, max := c.timeouts(); def > max {
		return fmt.Errorf("build: default timeout %s exceeds max timeout %s", def, max)
	}
	return validateBuildResources(c.BuildRequests, c.BuildLimits)
}

// validateBuildpacks checks the Buildpacks images of a cluster that can use them.
func (c ReconcilerConfig) validateBuildpacks() error {
	if !clusterarch.SupportsBuildpacks(c.Arch) {
		return nil
	}
	if c.BuildpacksImage == "" {
		return errors.New("build: buildpacks image is required")
	}
	if _, err := runImageLayoutPath(c.BuildpacksRunImage); err != nil {
		return err
	}
	if c.FunctionBuildpacks.isZero() {
		return nil
	}
	return c.FunctionBuildpacks.validate("function")
}

// supportedBuildResources are the only resource names a build step may set.
var supportedBuildResources = map[corev1.ResourceName]bool{
	corev1.ResourceCPU: true, corev1.ResourceMemory: true, corev1.ResourceEphemeralStorage: true,
}

func validateBuildResources(requests, limits corev1.ResourceList) error {
	for _, list := range []corev1.ResourceList{requests, limits} {
		for name, q := range list {
			if !supportedBuildResources[name] {
				return fmt.Errorf("build: unsupported build resource %q", name)
			}
			if q.Sign() <= 0 {
				return fmt.Errorf("build: build resource %q must be positive", name)
			}
		}
	}
	for name, req := range requests {
		if lim, ok := limits[name]; ok && req.Cmp(lim) > 0 {
			return fmt.Errorf("build: build request for %q exceeds its limit", name)
		}
	}
	return nil
}
