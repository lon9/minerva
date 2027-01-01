package storage

import (
	"github.com/lon9/minerva/pkg/idfmt"
	"github.com/lon9/minerva/pkg/managedlabel"
)

const (
	// maxProjectIDLength keeps "proj-<project_id>-storage" within a Namespace
	// name's 63 characters.
	maxProjectIDLength = 49
	// maxBucketNameLength is the DNS-1123 label limit; the name is metadata.name.
	maxBucketNameLength     = 63
	maxEnvironmentRefLength = 253
)

// validateProjectID restricts project_id to what can safely be embedded in the
// storage Namespace name, so the service can only ever create
// proj-<project_id>-storage Namespaces (ADR-0072 Risks).
func validateProjectID(projectID string) error {
	if projectID == "" {
		return invalidArgument("project_id must not be empty")
	}
	if len(projectID) > maxProjectIDLength || !idfmt.DNS1123Label.MatchString(projectID) {
		return invalidArgument("project_id is malformed")
	}
	return nil
}

func validateBucketName(name string) error {
	if name == "" {
		return invalidArgument("name must not be empty")
	}
	if len(name) > maxBucketNameLength || !idfmt.DNS1123Label.MatchString(name) {
		return invalidArgument("name must be a DNS-1123 label of at most %d characters", maxBucketNameLength)
	}
	return nil
}

func validateEnvironmentRef(ref string) error {
	if len(ref) > maxEnvironmentRefLength {
		return invalidArgument("environment_ref must be at most %d characters", maxEnvironmentRefLength)
	}
	return nil
}

// validateLabels refuses labels other than the reserved managed-by label.
func validateLabels(labels map[string]string) error {
	if err := managedlabel.Validate(labels); err != nil {
		return invalidArgument("%v", err)
	}
	return nil
}
