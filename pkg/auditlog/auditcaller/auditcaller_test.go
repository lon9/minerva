package auditcaller

import (
	"testing"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/rbac"
)

func TestActorType(t *testing.T) {
	tests := []struct {
		name string
		c    caller.Caller
		want auditlog.ActorType
	}{
		{"user", caller.Caller{Principal: rbac.Principal{Type: rbac.PrincipalUser}}, auditlog.ActorUser},
		{"service account", caller.Caller{Principal: rbac.Principal{Type: rbac.PrincipalServiceAccount}}, auditlog.ActorServiceAccount},
		{"operator", caller.Caller{IsOperator: true, Principal: rbac.Principal{Type: rbac.PrincipalUser}}, auditlog.ActorOperator},
		{"operator wins over service account", caller.Caller{IsOperator: true, Principal: rbac.Principal{Type: rbac.PrincipalServiceAccount}}, auditlog.ActorOperator},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ActorType(tt.c); got != tt.want {
				t.Fatalf("ActorType = %q, want %q", got, tt.want)
			}
		})
	}
}
