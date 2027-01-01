package database

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/idfmt"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/workloadid"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
)

// maxDisplayNameRunes mirrors the CRD schema (apis/paas/v1beta1/database_types.go) so callers
// get a clean INVALID_ARGUMENT instead of an opaque API-server rejection.
const maxDisplayNameRunes = 128

// planStorageCapGB is the largest storageGB each plan allows
// (docs/design/database-service-design.md 4章); the CRD enforces the same caps by CEL.
var planStorageCapGB = map[paasv1beta1.DatabasePlan]int32{
	paasv1beta1.DatabasePlanNano:   10,
	paasv1beta1.DatabasePlanSmall:  100,
	paasv1beta1.DatabasePlanMedium: 500,
}

// supportedVersions are the PostgreSQL major versions the CRD accepts.
var supportedVersions = map[string]bool{"16": true, "17": true, "18": true, "19": true}

// validateScope checks the identifiers every operation takes. They become a Namespace name and
// label values, so a malformed one is refused up front.
func validateScope(projectID, environmentID string) error {
	if projectID == "" {
		return invalidArgument("project_id must not be empty")
	}
	if !idfmt.IsEnvironmentID(environmentID) {
		return invalidArgument("environment_id is malformed")
	}
	return nil
}

func validateDatabaseID(id string) error {
	if !workloadid.Valid(workloadid.Database, id) {
		return invalidArgument("database_id is malformed")
	}
	return nil
}

// updatablePaths are the top-level fields UpdateDatabase can change. namedPaths adds name,
// which a mask may list only at its current value (fieldmask.CheckImmutable has refused any
// change by then); the rest is identity or status, and suspended has its own RPCs.
var (
	updatablePaths = []string{"display_name", "version", "plan", "storage_gb", "high_availability", "deletion_protection", "extensions", "labels"}
)

// changeFromMask reads the masked fields of resource, refusing a path no caller may set.
func changeFromMask(paths []string, resource *databasev1.Database) (specChange, error) {
	var change specChange
	for _, path := range paths {
		switch path {
		case "name":
		case "display_name":
			change.DisplayName = new(resource.GetDisplayName())
		case "version":
			change.Version = new(resource.GetVersion())
		case "plan":
			plan, err := planFromProto(resource.GetPlan())
			if err != nil {
				return change, err
			}
			change.Plan = &plan
		case "storage_gb":
			change.StorageGB = new(resource.GetStorageGb())
		case "high_availability":
			change.HighAvailability = new(resource.GetHighAvailability())
		case "deletion_protection":
			change.DeletionProtection = new(resource.GetDeletionProtection())
		case "extensions":
			extensions, err := resolveExtensions(resource.GetExtensions())
			if err != nil {
				return change, err
			}
			change.Extensions, change.ExtensionsSet = extensions, true
		case "labels":
			if err := validateLabels(resource.GetLabels()); err != nil {
				return change, err
			}
			change.Labels, change.LabelsSet = resource.GetLabels(), true
		default:
			return change, invalidArgument("update_mask: %q cannot be updated (updatable: %s)", path, strings.Join(updatablePaths, ", "))
		}
	}
	return change, nil
}

// supportedExtensions are the extensions the CRD accepts.
var supportedExtensions = map[string]bool{string(paasv1beta1.DatabaseExtensionVector): true}

// resolveExtensions validates the names and drops repeats, sorted so that the order a client
// sends them in is not a change. No extensions is nil.
func resolveExtensions(names []string) ([]paasv1beta1.DatabaseExtension, error) {
	var out []paasv1beta1.DatabaseExtension
	for _, name := range names {
		if !supportedExtensions[name] {
			return nil, invalidArgument("extension %q is not one the platform enables (vector); the owner creates a trusted extension with CREATE EXTENSION", name)
		}
		out = append(out, paasv1beta1.DatabaseExtension(name))
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// validateLabels refuses labels other than the reserved managed-by label.
func validateLabels(labels map[string]string) error {
	if err := managedlabel.Validate(labels); err != nil {
		return invalidArgument("%v", err)
	}
	return nil
}

// normalizeDisplayName trims the name and rejects what cannot be a display name: empty, longer
// than the schema allows, or holding control characters.
func normalizeDisplayName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", invalidArgument("display_name must not be empty")
	}
	if utf8.RuneCountInString(name) > maxDisplayNameRunes {
		return "", invalidArgument("display_name must be at most %d characters", maxDisplayNameRunes)
	}
	if strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", invalidArgument("display_name must not contain control characters")
	}
	return name, nil
}

func validateVersion(version string) error {
	if !supportedVersions[version] {
		return invalidArgument("version %q is not supported (16, 17, 18 or 19)", version)
	}
	return nil
}

func validatePlan(plan paasv1beta1.DatabasePlan) error {
	if _, ok := planStorageCapGB[plan]; !ok {
		return invalidArgument("plan %q is not one of db.nano, db.small, db.medium", plan)
	}
	return nil
}

// validateStorage checks storageGB against the plan's cap; plan must already be valid.
func validateStorage(plan paasv1beta1.DatabasePlan, storageGB int32) error {
	if storageGB < 1 {
		return invalidArgument("storage_gb must be at least 1")
	}
	if limit := planStorageCapGB[plan]; storageGB > limit {
		return invalidArgument("storage_gb %d exceeds the %d GB cap of plan %s", storageGB, limit, plan)
	}
	return nil
}

// versionNumber parses a version already known to be supported.
func versionNumber(version string) int {
	n, _ := strconv.Atoi(version)
	return n
}
