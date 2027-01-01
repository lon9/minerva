package caller

import (
	"net/http"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

const (
	procAllowed  = "/test.v1.Svc/Allowed"
	procAny      = "/test.v1.Svc/Any"
	procOperator = "/test.v1.Svc/OperatorOnly"
	procUnlisted = "/test.v1.Svc/Unlisted"
)

func bindingPolicy() ServiceBindingPolicy {
	return ServiceBindingPolicy{
		Trusted: map[string][]string{
			procAllowed: {"project"},
			procAny:     {AnyService},
		},
		OperatorOnly: []string{procOperator},
	}
}

func headers(principalType string, kv map[string]string) http.Header {
	h := http.Header{}
	h.Set(forwardauth.HeaderPrincipalID, "p-1")
	h.Set(forwardauth.HeaderPrincipalType, principalType)
	for k, v := range kv {
		h.Set(k, v)
	}
	return h
}

func trustedHeaders(name, group string) http.Header {
	kv := map[string]string{
		forwardauth.HeaderPrincipalTrustedSystemService: "true",
		forwardauth.HeaderPrincipalServiceName:          name,
	}
	if group != "" {
		kv[forwardauth.HeaderPrincipalServiceGroup] = group
	}
	return headers("service_account", kv)
}

func TestServiceBindingPolicy_Admit(t *testing.T) {
	operator := headers("user", map[string]string{forwardauth.HeaderPrincipalOperator: "true"})
	plainUser := headers("user", nil)
	untrustedSA := headers("service_account", nil)

	tests := []struct {
		name      string
		procedure string
		header    http.Header
		wantCode  connect.Code // 0 = admitted
	}{
		{"listed service by name when it has no group", procAllowed, trustedHeaders("project", ""), 0},
		{"listed service by group", procAllowed, trustedHeaders("project-eu", "project"), 0},
		{"group wins over a name that is listed", procAllowed, trustedHeaders("project", "storage"), connect.CodePermissionDenied},
		{"unlisted service is denied", procAllowed, trustedHeaders("storage", "storage"), connect.CodePermissionDenied},
		{"any-service admits a service with a group", procAny, trustedHeaders("storage", "storage"), 0},
		{"any-service admits a service identified by name", procAny, trustedHeaders("iam", ""), 0},
		{"a trusted service with neither name nor group is denied", procAny, trustedHeaders("", ""), connect.CodePermissionDenied},
		{"operator-only denies a trusted service", procOperator, trustedHeaders("project", ""), connect.CodePermissionDenied},
		{"an unlisted procedure denies a trusted service", procUnlisted, trustedHeaders("project", ""), connect.CodePermissionDenied},
		{"operators pass to the handler's own check", procOperator, operator, 0},
		{"operators pass on an unlisted procedure", procUnlisted, operator, 0},
		{"a plain user passes to the handler's own check", procAllowed, plainUser, 0},
		{"an untrusted service account passes to the handler's own check", procAllowed, untrustedSA, 0},
		{"a request without a principal is unauthenticated", procAllowed, http.Header{}, connect.CodeUnauthenticated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := bindingPolicy().Admit(tt.procedure, tt.header)
			if tt.wantCode == 0 {
				if err != nil {
					t.Fatalf("Admit() = %v, want nil", err)
				}
				return
			}
			if got := connect.CodeOf(err); got != tt.wantCode {
				t.Fatalf("Admit() code = %v (err %v), want %v", got, err, tt.wantCode)
			}
		})
	}
}

func TestServiceBindingInterceptor_DeniesBeforeTheHandlerRuns(t *testing.T) {
	// Arrange
	interceptor := ServiceBindingInterceptor(bindingPolicy())

	// Act
	ran, err := connecttest.Probe(t, procAllowed, trustedHeaders("storage", "storage"), interceptor)

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want PermissionDenied", err)
	}
	if ran {
		t.Fatal("handler ran for a denied caller")
	}
}

func TestServiceBindingInterceptor_AdmitsTheBoundService(t *testing.T) {
	// Arrange
	interceptor := ServiceBindingInterceptor(bindingPolicy())

	// Act
	ran, err := connecttest.Probe(t, procAllowed, trustedHeaders("project", "project"), interceptor)

	// Assert
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if !ran {
		t.Fatal("handler did not run for the bound service")
	}
}

func TestServiceBindingPolicy_Validate(t *testing.T) {
	all := []string{procAllowed, procAny, procOperator}
	tests := []struct {
		name    string
		policy  ServiceBindingPolicy
		all     []string
		wantErr bool
	}{
		{"every procedure classified", bindingPolicy(), all, false},
		{"a procedure missing from the policy", bindingPolicy(), append([]string{procUnlisted}, all...), true},
		{"a policy entry that is not a procedure", ServiceBindingPolicy{
			Trusted: map[string][]string{procAllowed: {"project"}, "/test.v1.Svc/Typo": {"project"}}, OperatorOnly: []string{procAny, procOperator},
		}, all, true},
		{"a procedure both trusted and operator-only", ServiceBindingPolicy{
			Trusted: map[string][]string{procAllowed: {"project"}, procAny: {AnyService}, procOperator: {"project"}}, OperatorOnly: []string{procOperator},
		}, all, true},
		{"a trusted procedure with no allowed service", ServiceBindingPolicy{
			Trusted: map[string][]string{procAllowed: {}, procAny: {AnyService}}, OperatorOnly: []string{procOperator},
		}, all, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.policy.Validate(tt.all)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
