package application

import (
	"slices"
	"strings"
	"unicode/utf8"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/idfmt"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/resname"
	"github.com/lon9/minerva/pkg/workloadid"
)

const (
	maxDisplayNameRunes = 128
	maxTargetPercent    = 100
)

// validateScope checks the identifiers every operation takes. They become a
// Namespace name and label values, so a malformed one is refused up front.
func validateScope(projectID, environmentID string) error {
	if projectID == "" {
		return invalidArgument("project_id must not be empty")
	}
	if !idfmt.IsEnvironmentID(environmentID) {
		return invalidArgument("environment_id is malformed")
	}
	return nil
}

// validateName requires a DNS-1035 label of at most 40 characters (ADR-0130):
// it identifies the Application in its Environment, and a web Application's
// default hostname is derived from it (ADR-0080).
func validateName(name string) error {
	if name == "" {
		return invalidArgument("name is required")
	}
	if err := resname.Validate(name); err != nil {
		return invalidArgument("%v", err)
	}
	return nil
}

// validateKindAndName resolves the kind (web when unset) and checks the name,
// which both kinds need (ADR-0130).
func validateKindAndName(kind paasv1beta1.ApplicationKind, name string) (paasv1beta1.ApplicationKind, error) {
	switch kind {
	case "", paasv1beta1.ApplicationKindWeb:
		return paasv1beta1.ApplicationKindWeb, validateName(name)
	case paasv1beta1.ApplicationKindWorker:
		return kind, validateName(name)
	default:
		return "", invalidArgument("kind must be web or worker")
	}
}

// accessForKind resolves the access settings to store (ADR-0122): a web
// Application defaults to IAM, a worker is not exposed and takes none.
func accessForKind(kind paasv1beta1.ApplicationKind, auth paasv1beta1.ApplicationAuth) (*paasv1beta1.ApplicationAccess, error) {
	switch auth {
	case "", paasv1beta1.ApplicationAuthIAM, paasv1beta1.ApplicationAuthPublic:
	default:
		return nil, invalidArgument("access_auth must be IAM or PUBLIC")
	}
	if kind == paasv1beta1.ApplicationKindWorker {
		if auth != "" {
			return nil, invalidArgument("access_auth must not be set for a worker application")
		}
		return nil, nil
	}
	if auth == "" {
		auth = paasv1beta1.ApplicationAuthIAM
	}
	return &paasv1beta1.ApplicationAccess{Auth: auth}, nil
}

// updatablePaths are the top-level fields UpdateApplication can change.
// namedPaths adds name and kind, which a mask may list only at their current
// value (fieldmask.CheckImmutable has refused any change by then), so that a
// caller can send every field it owns; the rest is identity or status.
var (
	updatablePaths = []string{"display_name", "scaling", "resources", "auto_build", "access_auth", "volumes", "labels"}
	namedPaths     = append([]string{"name", "kind"}, updatablePaths...)
)

// validateLabels refuses labels other than the reserved managed-by label.
func validateLabels(labels map[string]string) error {
	if err := managedlabel.Validate(labels); err != nil {
		return invalidArgument("%v", err)
	}
	return nil
}

// touches reports whether a resolved mask changes field or something under it.
func touches(paths []string, field string) bool {
	for _, p := range paths {
		if p == field || strings.HasPrefix(p, field+".") {
			return true
		}
	}
	return false
}

// requireUpdatable refuses a mask naming a field the caller cannot set.
func requireUpdatable(paths []string) error {
	for _, p := range paths {
		top, _, _ := strings.Cut(p, ".")
		if !slices.Contains(namedPaths, top) {
			return invalidArgument("update_mask: %q cannot be updated (updatable: %s)", p, strings.Join(updatablePaths, ", "))
		}
	}
	return nil
}

func validateApplicationID(id string) error {
	if !workloadid.Valid(workloadid.Application, id) {
		return invalidArgument("application_id is malformed")
	}
	return nil
}

func validateDisplayName(name string) error {
	if name == "" {
		return invalidArgument("display_name must not be empty")
	}
	if utf8.RuneCountInString(name) > maxDisplayNameRunes {
		return invalidArgument("display_name must be at most %d characters", maxDisplayNameRunes)
	}
	return nil
}

// validateScaling mirrors the CRD's schema rules so callers get a clean
// INVALID_ARGUMENT instead of an opaque API-server rejection.
func validateScaling(p *paasv1beta1.ScalingPolicy) error {
	if p == nil {
		return nil
	}
	if p.MinReplicas < 1 {
		return invalidArgument("scaling.min_replicas must be at least 1")
	}
	if p.MaxReplicas < p.MinReplicas {
		return invalidArgument("scaling.max_replicas must be at least min_replicas")
	}
	if p.TargetUtilization < 0 || p.TargetUtilization > maxTargetPercent {
		return invalidArgument("scaling.target_utilization must be between 1 and %d", maxTargetPercent)
	}
	switch p.Metric {
	case "", paasv1beta1.ScalingMetricCPU, paasv1beta1.ScalingMetricMemory:
	default:
		return invalidArgument("scaling.metric must be cpu or memory")
	}
	return nil
}
