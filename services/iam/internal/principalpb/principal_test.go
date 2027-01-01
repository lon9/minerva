package principalpb_test

import (
	"testing"

	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/internal/principalpb"
)

func TestFromProto(t *testing.T) {
	cases := []struct {
		name string
		in   *iamv1.Principal
		want rbac.Principal
	}{
		{"user", &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "u1"}, rbac.Principal{Type: rbac.PrincipalUser, ID: "u1"}},
		{"service_account", &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT, PrincipalId: "sa1"}, rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa1"}},
		{"group", &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_GROUP, PrincipalId: "g1"}, rbac.Principal{Type: rbac.PrincipalGroup, ID: "g1"}},
		{"project_agent", &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_PROJECT_AGENT, PrincipalId: "p1"}, rbac.Principal{Type: rbac.PrincipalProjectAgent, ID: "p1"}},
		{"unspecified defaults to user", &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_UNSPECIFIED, PrincipalId: "x1"}, rbac.Principal{Type: rbac.PrincipalUser, ID: "x1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			got := principalpb.FromProto(tc.in)

			// Assert
			if got != tc.want {
				t.Errorf("FromProto(%v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestToProto(t *testing.T) {
	cases := []struct {
		name string
		in   rbac.Principal
		want *iamv1.Principal
	}{
		{"user", rbac.Principal{Type: rbac.PrincipalUser, ID: "u1"}, &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "u1"}},
		{"service_account", rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "sa1"}, &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT, PrincipalId: "sa1"}},
		{"group", rbac.Principal{Type: rbac.PrincipalGroup, ID: "g1"}, &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_GROUP, PrincipalId: "g1"}},
		{"project_agent", rbac.Principal{Type: rbac.PrincipalProjectAgent, ID: "p1"}, &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_PROJECT_AGENT, PrincipalId: "p1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			got := principalpb.ToProto(tc.in)

			// Assert
			if got.GetPrincipalType() != tc.want.GetPrincipalType() || got.GetPrincipalId() != tc.want.GetPrincipalId() {
				t.Errorf("ToProto(%v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestFromProto_ToProto_roundTrip(t *testing.T) {
	for _, want := range []rbac.Principal{
		{Type: rbac.PrincipalUser, ID: "u1"},
		{Type: rbac.PrincipalServiceAccount, ID: "sa1"},
		{Type: rbac.PrincipalGroup, ID: "g1"},
		{Type: rbac.PrincipalProjectAgent, ID: "p1"},
	} {
		// Act
		got := principalpb.FromProto(principalpb.ToProto(want))

		// Assert
		if got != want {
			t.Errorf("round trip of %v = %v", want, got)
		}
	}
}
