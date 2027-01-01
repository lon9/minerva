package kv

import (
	"strings"
	"unicode"
	"unicode/utf8"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/idfmt"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/workloadid"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
)

// maxDisplayNameRunes mirrors the CRD schema (apis/paas/v1beta1/kvstore_types.go).
const maxDisplayNameRunes = 128

// planMaxmemoryMiB is each plan's maxmemory; the Orchestrator's kvPlans must agree. It weighs
// the plan for the Project limit and the cluster quota.
var planMaxmemoryMiB = map[paasv1beta1.KVPlan]int{
	paasv1beta1.KVPlanNano:   64,
	paasv1beta1.KVPlanSmall:  256,
	paasv1beta1.KVPlanMedium: 1024,
}

var planToProtoEnum = map[paasv1beta1.KVPlan]kvv1.KVPlan{
	paasv1beta1.KVPlanNano:   kvv1.KVPlan_KV_PLAN_NANO,
	paasv1beta1.KVPlanSmall:  kvv1.KVPlan_KV_PLAN_SMALL,
	paasv1beta1.KVPlanMedium: kvv1.KVPlan_KV_PLAN_MEDIUM,
}

var evictionToProtoEnum = map[paasv1beta1.KVEvictionPolicy]kvv1.KVEvictionPolicy{
	paasv1beta1.KVEvictionAllKeysLRU:  kvv1.KVEvictionPolicy_KV_EVICTION_POLICY_ALLKEYS_LRU,
	paasv1beta1.KVEvictionVolatileLRU: kvv1.KVEvictionPolicy_KV_EVICTION_POLICY_VOLATILE_LRU,
	paasv1beta1.KVEvictionNoEviction:  kvv1.KVEvictionPolicy_KV_EVICTION_POLICY_NOEVICTION,
}

// planFromProto maps the wire enum to the CRD plan. UNSPECIFIED maps to the empty plan, which
// validatePlan then rejects; a value this build does not know is refused here.
func planFromProto(plan kvv1.KVPlan) (paasv1beta1.KVPlan, error) {
	if plan == kvv1.KVPlan_KV_PLAN_UNSPECIFIED {
		return "", nil
	}
	for crd, wire := range planToProtoEnum {
		if wire == plan {
			return crd, nil
		}
	}
	return "", invalidArgument("plan %d is not a known plan", plan)
}

func evictionFromProto(p kvv1.KVEvictionPolicy) (paasv1beta1.KVEvictionPolicy, error) {
	if p == kvv1.KVEvictionPolicy_KV_EVICTION_POLICY_UNSPECIFIED {
		return "", nil
	}
	for crd, wire := range evictionToProtoEnum {
		if wire == p {
			return crd, nil
		}
	}
	return "", invalidArgument("eviction_policy %d is not a known policy", p)
}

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

func validateKVID(id string) error {
	if !workloadid.Valid(workloadid.KV, id) {
		return invalidArgument("kv_store_id is malformed")
	}
	return nil
}

func validatePlan(plan paasv1beta1.KVPlan) error {
	if _, ok := planMaxmemoryMiB[plan]; !ok {
		return invalidArgument("plan %q is not one of kv.nano, kv.small, kv.medium", plan)
	}
	return nil
}

func validateEviction(p paasv1beta1.KVEvictionPolicy) error {
	if _, ok := evictionToProtoEnum[p]; !ok {
		return invalidArgument("eviction_policy %q is not one of allkeys-lru, volatile-lru, noeviction", p)
	}
	return nil
}

// updatablePaths are the top-level fields UpdateKVStore can change. name may be listed only at
// its current value (fieldmask.CheckImmutable refuses any change by then); suspended has its own
// RPCs.
var updatablePaths = []string{"display_name", "plan", "eviction_policy", "labels"}

// changeFromMask reads the masked fields of resource, refusing a path no caller may set.
func changeFromMask(paths []string, resource *kvv1.KVStore) (specChange, error) {
	var change specChange
	for _, path := range paths {
		switch path {
		case "name":
		case "display_name":
			v := resource.GetDisplayName()
			change.DisplayName = &v
		case "plan":
			plan, err := planFromProto(resource.GetPlan())
			if err != nil {
				return change, err
			}
			change.Plan = &plan
		case "eviction_policy":
			p, err := evictionFromProto(resource.GetEvictionPolicy())
			if err != nil {
				return change, err
			}
			change.EvictionPolicy = &p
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

// validateLabels refuses labels other than the reserved managed-by label.
func validateLabels(labels map[string]string) error {
	if err := managedlabel.Validate(labels); err != nil {
		return invalidArgument("%v", err)
	}
	return nil
}

// normalizeDisplayName trims the name and rejects what cannot be a display name.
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
