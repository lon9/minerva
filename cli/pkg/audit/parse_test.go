package audit

import (
	"testing"

	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

func TestParseActorType(t *testing.T) {
	tests := []struct {
		in      string
		want    auditv1.ActorType
		wantErr bool
	}{
		{"", auditv1.ActorType_ACTOR_TYPE_UNSPECIFIED, false},
		{"user", auditv1.ActorType_ACTOR_TYPE_USER, false},
		{"USER", auditv1.ActorType_ACTOR_TYPE_USER, false},
		{"service_account", auditv1.ActorType_ACTOR_TYPE_SERVICE_ACCOUNT, false},
		{"operator", auditv1.ActorType_ACTOR_TYPE_OPERATOR, false},
		{"robot", 0, true},
	}
	for _, tt := range tests {
		got, err := ParseActorType(tt.in)
		if tt.wantErr {
			if err == nil {
				t.Errorf("ParseActorType(%q): want error, got nil", tt.in)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseActorType(%q): %v", tt.in, err)
			continue
		}
		if got != tt.want {
			t.Errorf("ParseActorType(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestParseOutcome(t *testing.T) {
	tests := []struct {
		in      string
		want    auditv1.Outcome
		wantErr bool
	}{
		{"", auditv1.Outcome_OUTCOME_UNSPECIFIED, false},
		{"success", auditv1.Outcome_OUTCOME_SUCCESS, false},
		{"denied", auditv1.Outcome_OUTCOME_DENIED, false},
		{"error", auditv1.Outcome_OUTCOME_ERROR, false},
		{"maybe", 0, true},
	}
	for _, tt := range tests {
		got, err := ParseOutcome(tt.in)
		if tt.wantErr {
			if err == nil {
				t.Errorf("ParseOutcome(%q): want error, got nil", tt.in)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseOutcome(%q): %v", tt.in, err)
			continue
		}
		if got != tt.want {
			t.Errorf("ParseOutcome(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestParseRetentionClass(t *testing.T) {
	tests := []struct {
		in      string
		want    auditv1.RetentionClass
		wantErr bool
	}{
		{"30d", auditv1.RetentionClass_RETENTION_CLASS_30D, false},
		{"90d", auditv1.RetentionClass_RETENTION_CLASS_90D, false},
		{"365d", auditv1.RetentionClass_RETENTION_CLASS_365D, false},
		{"", 0, true},
		{"forever", 0, true},
	}
	for _, tt := range tests {
		got, err := parseRetentionClass(tt.in)
		if tt.wantErr {
			if err == nil {
				t.Errorf("parseRetentionClass(%q): want error, got nil", tt.in)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseRetentionClass(%q): %v", tt.in, err)
			continue
		}
		if got != tt.want {
			t.Errorf("parseRetentionClass(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestFormatActorTypeOutcomeRetentionClass(t *testing.T) {
	if got := formatActorType(auditv1.ActorType_ACTOR_TYPE_OPERATOR); got != "operator" {
		t.Errorf("formatActorType(OPERATOR) = %q, want %q", got, "operator")
	}
	if got := formatOutcome(auditv1.Outcome_OUTCOME_DENIED); got != "denied" {
		t.Errorf("formatOutcome(DENIED) = %q, want %q", got, "denied")
	}
	if got := formatRetentionClass(auditv1.RetentionClass_RETENTION_CLASS_365D); got != "365d" {
		t.Errorf("formatRetentionClass(365D) = %q, want %q", got, "365d")
	}
}
