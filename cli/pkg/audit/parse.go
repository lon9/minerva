package audit

import (
	"fmt"
	"strings"

	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

// ParseActorType parses an --actor-type flag value, treating an empty
// string as ACTOR_TYPE_UNSPECIFIED (no filter).
func ParseActorType(s string) (auditv1.ActorType, error) {
	switch strings.ToLower(s) {
	case "":
		return auditv1.ActorType_ACTOR_TYPE_UNSPECIFIED, nil
	case "user":
		return auditv1.ActorType_ACTOR_TYPE_USER, nil
	case "service_account":
		return auditv1.ActorType_ACTOR_TYPE_SERVICE_ACCOUNT, nil
	case "operator":
		return auditv1.ActorType_ACTOR_TYPE_OPERATOR, nil
	default:
		return 0, fmt.Errorf("unknown --actor-type %q (want user, service_account, or operator)", s)
	}
}

// ParseOutcome parses an --outcome flag value, treating an empty string as
// OUTCOME_UNSPECIFIED (no filter).
func ParseOutcome(s string) (auditv1.Outcome, error) {
	switch strings.ToLower(s) {
	case "":
		return auditv1.Outcome_OUTCOME_UNSPECIFIED, nil
	case "success":
		return auditv1.Outcome_OUTCOME_SUCCESS, nil
	case "denied":
		return auditv1.Outcome_OUTCOME_DENIED, nil
	case "error":
		return auditv1.Outcome_OUTCOME_ERROR, nil
	default:
		return 0, fmt.Errorf("unknown --outcome %q (want success, denied, or error)", s)
	}
}

// parseRetentionClass parses a --retention-class flag value. Unlike
// ParseActorType/ParseOutcome, an empty string is invalid: retention class
// is always required when setting a policy (audit-log-design.md 4.2 節).
func parseRetentionClass(s string) (auditv1.RetentionClass, error) {
	switch strings.ToLower(s) {
	case "30d":
		return auditv1.RetentionClass_RETENTION_CLASS_30D, nil
	case "90d":
		return auditv1.RetentionClass_RETENTION_CLASS_90D, nil
	case "365d":
		return auditv1.RetentionClass_RETENTION_CLASS_365D, nil
	default:
		return 0, fmt.Errorf("unknown --retention-class %q (want 30d, 90d, or 365d)", s)
	}
}

func formatActorType(t auditv1.ActorType) string {
	return strings.ToLower(strings.TrimPrefix(t.String(), "ACTOR_TYPE_"))
}

func formatOutcome(o auditv1.Outcome) string {
	return strings.ToLower(strings.TrimPrefix(o.String(), "OUTCOME_"))
}

func formatRetentionClass(c auditv1.RetentionClass) string {
	return strings.ToLower(strings.TrimPrefix(c.String(), "RETENTION_CLASS_"))
}
