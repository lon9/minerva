// Package bindingtest is the shared test for a service's caller binding
// policy (ADR-0125, IMP-05): every RPC classified, and each RPC admitting
// exactly the trusted services that really call it.
package bindingtest

import (
	"net/http"
	"slices"
	"testing"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// Verify checks policy against procedures (see caller.Procedures) and want,
// which maps each Trusted procedure to the identities that may call it
// (caller.AnyService for any trusted service). It fails when
//   - a procedure is unclassified or the policy names an unknown one;
//   - the policy's allowed set for a procedure differs from want;
//   - a trusted service outside the set is admitted to a Trusted procedure, or
//     one that is allowed is refused;
//   - any trusted service is admitted to an OperatorOnly procedure;
//   - an Operator or a plain user is refused (the handler's own guard decides).
func Verify(t *testing.T, policy caller.ServiceBindingPolicy, procedures []string, want map[string][]string) {
	t.Helper()
	if err := policy.Validate(procedures); err != nil {
		t.Fatal(err)
	}
	for proc, allowed := range want {
		got := policy.Trusted[proc]
		if !slices.Equal(sorted(got), sorted(allowed)) {
			t.Errorf("%s allowed = %v, want %v", proc, got, allowed)
		}
	}
	for proc := range policy.Trusted {
		if _, ok := want[proc]; !ok {
			t.Errorf("%s is Trusted in the policy but has no expectation", proc)
		}
	}

	const intruder = "intruder-service"
	for proc, allowed := range want {
		for _, id := range allowed {
			if id == caller.AnyService {
				id = "some-service"
			}
			if err := policy.Admit(proc, trusted(id)); err != nil {
				t.Errorf("%s: allowed service %q refused: %v", proc, id, err)
			}
		}
		err := policy.Admit(proc, trusted(intruder))
		if slices.Contains(allowed, caller.AnyService) {
			if err != nil {
				t.Errorf("%s: AnyService refused a trusted service: %v", proc, err)
			}
		} else if connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("%s: unlisted trusted service got %v, want PermissionDenied", proc, err)
		}
	}
	for _, proc := range policy.OperatorOnly {
		if err := policy.Admit(proc, trusted("any-service")); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("%s (OperatorOnly): trusted service got %v, want PermissionDenied", proc, err)
		}
	}
	for _, proc := range procedures {
		for name, h := range map[string]http.Header{"operator": operator(), "user": user()} {
			if err := policy.Admit(proc, h); err != nil {
				t.Errorf("%s: %s must reach the handler's own guard, got %v", proc, name, err)
			}
		}
	}
}

func sorted(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}

func trusted(service string) http.Header {
	h := http.Header{}
	h.Set(forwardauth.HeaderPrincipalID, "p-1")
	h.Set(forwardauth.HeaderPrincipalType, "service_account")
	h.Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	h.Set(forwardauth.HeaderPrincipalServiceName, service)
	return h
}

func operator() http.Header {
	h := http.Header{}
	h.Set(forwardauth.HeaderPrincipalID, "op-1")
	h.Set(forwardauth.HeaderPrincipalType, "user")
	h.Set(forwardauth.HeaderPrincipalOperator, "true")
	return h
}

func user() http.Header {
	h := http.Header{}
	h.Set(forwardauth.HeaderPrincipalID, "u-1")
	h.Set(forwardauth.HeaderPrincipalType, "user")
	return h
}
