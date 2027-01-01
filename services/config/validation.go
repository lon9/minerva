package config

import (
	"slices"
	"sort"

	"k8s.io/apimachinery/pkg/util/validation"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/idfmt"
	"github.com/lon9/minerva/pkg/workloadid"
	"github.com/lon9/minerva/pkg/workloadspec"
)

const (
	// maxConfigNameLength keeps the config-name label value, "<config>-<revision>"
	// and "cfg-<config>-<revision>" well inside Kubernetes' name and label limits.
	maxConfigNameLength = 40
	// maxKeys bounds the keys of one revision (data and refs together).
	maxKeys = 256
	// maxTotalBytes bounds the keys plus values of one revision: the ConfigRevision
	// and the Secret each stay far below etcd's ~1.5 MiB object limit.
	maxTotalBytes = 512 * 1024
	// maxSecretRefs stays below the Secret Service's per-principal burst, so one revision
	// cannot be rate limited half way through.
	maxSecretRefs = 50
	// maxNameLength bounds a revision name taken from a request.
	maxNameLength = maxConfigNameLength + 12
)

// validateScope checks the identifiers every operation takes.
func validateScope(projectID, environmentID string) error {
	if projectID == "" {
		return invalidArgument("project_id must not be empty")
	}
	if !idfmt.IsEnvironmentID(environmentID) {
		return invalidArgument("environment_id is malformed")
	}
	return nil
}

func validateConfigName(name string) error {
	if name == "" {
		return invalidArgument("config_name must not be empty")
	}
	if len(name) > maxConfigNameLength || !idfmt.DNS1123Label.MatchString(name) {
		return invalidArgument("config_name must be a DNS label of at most %d characters", maxConfigNameLength)
	}
	return nil
}

// validateRevisionName only rejects names that could never exist; whether one
// does is the lookup's business.
func validateRevisionName(name string) error {
	if len(name) > maxNameLength || !idfmt.DNS1123Label.MatchString(name) {
		return invalidArgument("name is malformed")
	}
	return nil
}

// validateEntries checks the keys are environment variable names (they reach
// the Pod through envFrom, which skips any other key), that every variable name
// is used once across the four sources, and that the revision is non-empty and bounded.
func validateEntries(data map[string]string, secretRefs []paasv1beta1.SecretRef, refs []paasv1beta1.DatabaseRef, kvRefs []paasv1beta1.KVRef) error {
	keys := len(data) + len(secretRefs) + len(refs) + len(kvRefs)
	if keys == 0 {
		return invalidArgument("data, secret_refs, database_refs or kv_refs must contain at least one key")
	}
	if keys > maxKeys {
		return invalidArgument("at most %d keys are allowed per revision", maxKeys)
	}
	total := 0
	for k, v := range data {
		if errs := validation.IsCIdentifier(k); len(errs) > 0 {
			return invalidArgument("key %q must be a valid environment variable name", k)
		}
		if workloadspec.IsReservedEnvName(k) {
			return invalidArgument("key %q is reserved: the %s prefix belongs to the platform", k, workloadspec.ReservedEnvPrefix)
		}
		total += len(k) + len(v)
	}
	if total > maxTotalBytes {
		return invalidArgument("keys and values must total at most %d bytes", maxTotalBytes)
	}
	// Every ref name is an environment variable of its own: it may not repeat a key of data,
	// nor another ref of any kind.
	taken := make(map[string]struct{}, len(secretRefs)+len(refs)+len(kvRefs))
	if err := validateSecretRefs(secretRefs, data, taken); err != nil {
		return err
	}
	if err := validateDatabaseRefs(refs, data, taken); err != nil {
		return err
	}
	return validateKVRefs(kvRefs, data, taken)
}

// validateSecretRefs checks the shape only; whether the version can be read is the
// Secret Service's answer.
func validateSecretRefs(refs []paasv1beta1.SecretRef, data map[string]string, taken map[string]struct{}) error {
	if len(refs) > maxSecretRefs {
		return invalidArgument("at most %d secret_refs are allowed per revision", maxSecretRefs)
	}
	for _, ref := range refs {
		if err := validateRefName("secret_refs", ref.Name, data, taken); err != nil {
			return err
		}
		if ref.Secret == "" {
			return invalidArgument("secret_refs %q: secret must not be empty", ref.Name)
		}
		if ref.Version < 1 {
			return invalidArgument("secret_refs %q: version must be 1 or greater", ref.Name)
		}
	}
	return nil
}

// validateDatabaseRefs checks what can be known without the cluster: each ref
// names a well-formed Database and a known credential key, is exposed under a
// valid and otherwise unused variable name. taken collects the names used by refs.
func validateDatabaseRefs(refs []paasv1beta1.DatabaseRef, data map[string]string, taken map[string]struct{}) error {
	for _, ref := range refs {
		if err := validateRefName("database_refs", ref.Name, data, taken); err != nil {
			return err
		}
		if !workloadid.Valid(workloadid.Database, ref.DatabaseID) {
			return invalidArgument("database_refs %q: database_id is malformed", ref.Name)
		}
		if !slices.Contains(paasv1beta1.DatabaseCredentialKeys, ref.Key) {
			return invalidArgument("database_refs %q: key must be one of %v", ref.Name, paasv1beta1.DatabaseCredentialKeys)
		}
	}
	return nil
}

// validateKVRefs is validateDatabaseRefs for KVStores.
func validateKVRefs(refs []paasv1beta1.KVRef, data map[string]string, taken map[string]struct{}) error {
	for _, ref := range refs {
		if err := validateRefName("kv_refs", ref.Name, data, taken); err != nil {
			return err
		}
		if !workloadid.Valid(workloadid.KV, ref.KVID) {
			return invalidArgument("kv_refs %q: kv_store_id is malformed", ref.Name)
		}
		if !slices.Contains(paasv1beta1.KVCredentialKeys, ref.Key) {
			return invalidArgument("kv_refs %q: key must be one of %v", ref.Name, paasv1beta1.KVCredentialKeys)
		}
	}
	return nil
}

// validateRefName checks name is a usable environment variable and claims it in taken.
func validateRefName(field, name string, data map[string]string, taken map[string]struct{}) error {
	if errs := validation.IsCIdentifier(name); len(errs) > 0 {
		return invalidArgument("%s name %q must be a valid environment variable name", field, name)
	}
	if workloadspec.IsReservedEnvName(name) {
		return invalidArgument("%s name %q is reserved: the %s prefix belongs to the platform", field, name, workloadspec.ReservedEnvPrefix)
	}
	_, inData := data[name]
	if _, dup := taken[name]; dup || inData {
		return invalidArgument("key %q must appear in only one of data, secret_refs, database_refs and kv_refs", name)
	}
	taken[name] = struct{}{}
	return nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
