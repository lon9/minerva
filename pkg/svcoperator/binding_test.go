package svcoperator_test

import (
	"net/http"
	"testing"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/svcoperator"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

func TestBindingPolicy_ClassifiesEveryRPC(t *testing.T) {
	svc := serviceoperatorv1.File_paas_serviceoperator_v1_service_operator_proto.Services().ByName("ServiceOperatorService")
	if svc == nil {
		t.Fatal("ServiceOperatorService descriptor not found")
	}
	var procedures []string
	for i := 0; i < svc.Methods().Len(); i++ {
		procedures = append(procedures, "/"+string(svc.FullName())+"/"+string(svc.Methods().Get(i).Name()))
	}
	if err := svcoperator.BindingPolicy().Validate(procedures); err != nil {
		t.Fatal(err)
	}
}

func trustedHeaders(service string) http.Header {
	h := http.Header{}
	h.Set(forwardauth.HeaderPrincipalID, "p-1")
	h.Set(forwardauth.HeaderPrincipalType, "service_account")
	h.Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	h.Set(forwardauth.HeaderPrincipalServiceName, service)
	return h
}

func TestBindingPolicy_OnlyTheCallingServiceIsAdmitted(t *testing.T) {
	policy := svcoperator.BindingPolicy()
	tests := []struct {
		procedure string
		allowed   string
	}{
		{serviceoperatorv1connect.ServiceOperatorServiceDescribeCatalogProcedure, "iam"},
		{serviceoperatorv1connect.ServiceOperatorServiceOnProjectServiceEnabledProcedure, "project"},
		{serviceoperatorv1connect.ServiceOperatorServiceOnProjectDeletedProcedure, "project"},
		{serviceoperatorv1connect.ServiceOperatorServiceOnEnvironmentDeletedProcedure, "project"},
		{serviceoperatorv1connect.ServiceOperatorServiceOnTaskClosedProcedure, "project"},
	}
	for _, tc := range tests {
		if err := policy.Admit(tc.procedure, trustedHeaders(tc.allowed)); err != nil {
			t.Errorf("%s: %q should be admitted: %v", tc.procedure, tc.allowed, err)
		}
		err := policy.Admit(tc.procedure, trustedHeaders("storage"))
		if connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("%s: storage should be denied, got %v", tc.procedure, err)
		}
	}
}
