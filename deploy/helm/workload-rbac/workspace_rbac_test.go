package workloadrbac

import "testing"

// workspace-admin holds exactly what it uses (ADR-0161): no Pod creation, no attach, no Secrets.
func TestWorkspaceAdminGrantsExactlyWhatTheServiceUses(t *testing.T) {
	got := grants(t, loadAll(t), "ClusterRole", "workspace-admin")

	requireGrants(t, got, "paas.dev/environments", "get", "create")
	requireGrants(t, got, "paas.dev/workspaces", "get", "list", "create", "delete")
	requireGrants(t, got, "coordination.k8s.io/leases", "get", "create", "update", "delete")
	requireGrants(t, got, "/pods", "get")
	requireGrants(t, got, "/pods/exec", "create")
	for resource := range got {
		if resource == "/secrets" || resource == "/pods/attach" || resource == "/pods/portforward" {
			t.Errorf("workspace-admin must not be granted %s", resource)
		}
	}
	if got["/pods"]["create"] {
		t.Error("workspace-admin must not create Pods")
	}
}

type admissionDoc struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		MatchConditions []struct {
			Expression string `yaml:"expression"`
		} `yaml:"matchConditions"`
		Validations []struct {
			Expression string `yaml:"expression"`
		} `yaml:"validations"`
	} `yaml:"spec"`
}

func execPolicy(t *testing.T, sets ...string) (match, validation string, found bool) {
	t.Helper()
	for _, d := range helmDocuments[admissionDoc](t, ".", sets...) {
		if d.Kind == "ValidatingAdmissionPolicy" && d.Metadata.Name == "confine-workspace-exec" {
			return d.Spec.MatchConditions[0].Expression, d.Spec.Validations[0].Expression, true
		}
	}
	return "", "", false
}

// pods/exec cannot select Pods, so the admission policy must come with the grant.
func TestWorkspaceExecIsConfinedByAdmission(t *testing.T) {
	match, validation, found := execPolicy(t, "components.workspace=true", "platformIdentity.mode=oidcUser")

	if !found {
		t.Fatal("no confine-workspace-exec policy")
	}
	if want := "request.userInfo.username == 'platform:system:serviceaccount:workspace:workspace-admin'"; match != want {
		t.Errorf("match = %q, want %q", match, want)
	}
	if want := "request.subResource == 'exec' && request.namespace.startsWith('env-') && request.name.startsWith('ws-')"; validation != want {
		t.Errorf("validation = %q, want %q", validation, want)
	}
}

func TestWorkspaceRightsAreOffUnlessTheComponentIsOn(t *testing.T) {
	if _, _, found := execPolicy(t); found {
		t.Error("workspace rights must be off by default")
	}
}
