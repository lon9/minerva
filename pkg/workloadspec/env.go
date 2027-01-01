// Package workloadspec holds the validation rules that Release and Job share
// for the container they describe.
package workloadspec

import (
	"fmt"
	"regexp"
	"strings"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	maxEnvVars       = 128
	maxEnvValueBytes = 4096
)

// ReservedEnvPrefix marks the variables the platform injects into every
// Application and Function (MINERVA_API_URL, MINERVA_PROJECT_ID, ...). A tenant
// cannot set one: MINERVA_PROJECT_ID must always name the workload's own Project.
const ReservedEnvPrefix = "MINERVA_"

// IsReservedEnvName reports whether name is in the platform's namespace.
func IsReservedEnvName(name string) bool {
	return strings.HasPrefix(name, ReservedEnvPrefix)
}

// envVarName is the portable POSIX environment variable name.
var envVarName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ValidateEnv checks a container's literal environment: a bounded list of
// uniquely named variables with portable names and bounded values. The messages
// name the field "container.env" because both callers expose it under that name.
func ValidateEnv(env []paasv1beta1.EnvVar) error {
	if len(env) > maxEnvVars {
		return fmt.Errorf("container.env must have at most %d entries", maxEnvVars)
	}
	seen := make(map[string]struct{}, len(env))
	for _, e := range env {
		if !envVarName.MatchString(e.Name) {
			return fmt.Errorf("container.env name %q is not a valid environment variable name", e.Name)
		}
		if _, dup := seen[e.Name]; dup {
			return fmt.Errorf("container.env name %q is duplicated", e.Name)
		}
		if IsReservedEnvName(e.Name) {
			return fmt.Errorf("container.env name %q is reserved: the %s prefix belongs to the platform", e.Name, ReservedEnvPrefix)
		}
		seen[e.Name] = struct{}{}
		if len(e.Value) > maxEnvValueBytes {
			return fmt.Errorf("container.env value of %q exceeds %d bytes", e.Name, maxEnvValueBytes)
		}
	}
	return nil
}
