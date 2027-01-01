package workloadrbac

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/lon9/minerva/services/orchestrator"
)

// The tenant-isolation policies a workload cluster must have (OPS-05, ADR-0089: no switch to turn
// them off) are installed by this chart, in the same release as the controllers' RBAC. The
// orchestrator checks for exactly these names at reconcile time (IMP-13), so the two lists must agree.
var isolationPolicies = orchestrator.IsolationPolicies

// The Orchestrator reads each policy and its binding on every reconcile (IMP-13); without `get`
// on exactly these the check fails and no Environment ever becomes Ready.
func TestOrchestratorCanReadTheIsolationPoliciesItRequires(t *testing.T) {
	// Arrange
	objs := loadAll(t)

	// Act / Assert
	for _, resource := range []string{"validatingadmissionpolicies", "validatingadmissionpolicybindings"} {
		for _, name := range isolationPolicies {
			if !namedGet(objs, "orchestrator", "admissionregistration.k8s.io", resource, name) {
				t.Errorf("orchestrator cannot get %s/%s", resource, name)
			}
		}
		for _, r := range clusterRoleRules(objs, "orchestrator") {
			if slices.Contains(r.Resources, resource) && (len(r.ResourceNames) == 0 || slices.ContainsFunc(r.Verbs, func(v string) bool { return v != "get" })) {
				t.Errorf("orchestrator rule on %s must be get-only and named: %+v", resource, r)
			}
		}
	}
}

func clusterRoleRules(objs []manifest, name string) []rule {
	for _, o := range objs {
		if o.Kind == "ClusterRole" && o.Metadata.Name == name {
			return o.Rules
		}
	}
	return nil
}

func namedGet(objs []manifest, role, group, resource, name string) bool {
	for _, r := range clusterRoleRules(objs, role) {
		if slices.Contains(r.APIGroups, group) && slices.Contains(r.Resources, resource) &&
			slices.Contains(r.ResourceNames, name) && slices.Contains(r.Verbs, "get") {
			return true
		}
	}
	return false
}

func TestChartInstallsEveryIsolationPolicyWithADenyBinding(t *testing.T) {
	// Arrange / Act
	objs := render(t)

	// Assert
	for _, name := range isolationPolicies {
		if !hasObject(objs, "ValidatingAdmissionPolicy", name) {
			t.Errorf("chart does not install ValidatingAdmissionPolicy %s", name)
		}
		if !hasObject(objs, "ValidatingAdmissionPolicyBinding", name) {
			t.Errorf("chart does not install the binding of %s", name)
		}
	}
}

func TestChartInstallsTheDatabaseAPIServerEgressPolicy(t *testing.T) {
	if !hasObject(render(t), "CiliumClusterwideNetworkPolicy", "database-apiserver-egress") {
		t.Fatal("chart does not install CiliumClusterwideNetworkPolicy database-apiserver-egress")
	}
}

func TestIsolationPolicyBindingsDenyAndTheChartHasNoSwitch(t *testing.T) {
	// Arrange
	values, err := os.ReadFile("values.yaml")
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("helm", "template", "workload-rbac", ".", "--show-only", "templates/admission-"+isolationPolicies[0]+".yaml").Output()
	if err != nil {
		t.Fatal(err)
	}

	// Assert
	if !strings.Contains(string(out), "validationActions: [Deny]") {
		t.Errorf("binding does not deny:\n%s", out)
	}
	for _, name := range isolationPolicies {
		if strings.Contains(string(values), name) {
			t.Errorf("values.yaml mentions %s: the policies have no off switch", name)
		}
	}
}

func hasObject(objs []manifest, kind, name string) bool {
	for _, o := range objs {
		if o.Kind == kind && o.Metadata.Name == name {
			return true
		}
	}
	return false
}

// A policy this chart installs but the Orchestrator does not require could be missing from a
// cluster without anything showing it (the Workspace policies were added without joining the list).
func TestEveryAdmissionPolicyOfTheChartIsRequiredByTheOrchestrator(t *testing.T) {
	for _, o := range render(t) {
		if o.Kind == "ValidatingAdmissionPolicy" && !slices.Contains(isolationPolicies, o.Metadata.Name) {
			t.Errorf("ValidatingAdmissionPolicy %s is not in orchestrator.IsolationPolicies", o.Metadata.Name)
		}
	}
}
