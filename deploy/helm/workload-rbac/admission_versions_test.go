package workloadrbac

import (
	"bytes"
	"errors"
	"io"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type admissionPolicy struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		MatchConstraints struct {
			ResourceRules []struct {
				APIGroups   []string `yaml:"apiGroups"`
				APIVersions []string `yaml:"apiVersions"`
				Resources   []string `yaml:"resources"`
			} `yaml:"resourceRules"`
		} `yaml:"matchConstraints"`
		Validations []struct {
			Expression string `yaml:"expression"`
		} `yaml:"validations"`
	} `yaml:"spec"`
}

type crd struct {
	Kind string `yaml:"kind"`
	Spec struct {
		Group string `yaml:"group"`
		Names struct {
			Plural string `yaml:"plural"`
		} `yaml:"names"`
		Versions []struct {
			Name   string `yaml:"name"`
			Served bool   `yaml:"served"`
		} `yaml:"versions"`
	} `yaml:"spec"`
}

func helmDocuments[T any](t *testing.T, chart string, sets ...string) []T {
	t.Helper()
	args := []string{"template", "release", chart}
	for _, s := range sets {
		args = append(args, "--set", s)
	}
	cmd := exec.Command("helm", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helm template %s: %v\n%s", chart, err, stderr.String())
	}
	var out []T
	dec := yaml.NewDecoder(&stdout)
	for {
		var doc T
		if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
			return out
		} else if err != nil {
			t.Fatalf("decode %s: %v", chart, err)
		}
		out = append(out, doc)
	}
}

func admissionPolicies(t *testing.T, sets ...string) []admissionPolicy {
	t.Helper()
	all := helmDocuments[admissionPolicy](t, ".", sets...)
	return slices.DeleteFunc(all, func(p admissionPolicy) bool { return p.Kind != "ValidatingAdmissionPolicy" })
}

// A rule that names a version the CRD does not serve matches no request, so the
// policy denies nothing and nothing reports it.
func TestAdmissionPoliciesMatchOnlyServedVersionsOfOurResources(t *testing.T) {
	served := map[string][]string{}
	for _, c := range helmDocuments[crd](t, "../paas-crds") {
		if c.Kind != "CustomResourceDefinition" || c.Spec.Group != "paas.dev" {
			continue
		}
		for _, v := range c.Spec.Versions {
			if v.Served {
				served[c.Spec.Names.Plural] = append(served[c.Spec.Names.Plural], v.Name)
			}
		}
	}

	checked := 0
	for _, p := range admissionPolicies(t) {
		for _, r := range p.Spec.MatchConstraints.ResourceRules {
			if !slices.Contains(r.APIGroups, "paas.dev") {
				continue
			}
			for _, resource := range r.Resources {
				plural, _, _ := strings.Cut(resource, "/")
				for _, version := range r.APIVersions {
					checked++
					if !slices.Contains(served[plural], version) {
						t.Errorf("policy %s matches %s %s, but paas-crds serves %v", p.Metadata.Name, plural, version, served[plural])
					}
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no policy rule on paas.dev was checked")
	}
}

// application-webhook calls a workload cluster as the Platform's own token, so
// the policy must name the same user its RoleBinding does (ADR-0097).
func TestBuildTriggerPolicyNamesTheWebhookInBothIdentityModes(t *testing.T) {
	for name, tc := range map[string]struct {
		sets []string
		want string
	}{
		"serviceAccount": {want: "'system:serviceaccount:paas-system:application-webhook'"},
		"oidcUser": {
			sets: []string{"platformIdentity.mode=oidcUser"},
			want: "'platform:system:serviceaccount:paas-system:application-webhook'",
		},
	} {
		t.Run(name, func(t *testing.T) {
			policies := admissionPolicies(t, tc.sets...)
			i := slices.IndexFunc(policies, func(p admissionPolicy) bool { return p.Metadata.Name == "restrict-build-trigger" })
			if i < 0 {
				t.Fatal("the chart renders no restrict-build-trigger policy")
			}
			expression := policies[i].Spec.Validations[0].Expression
			if !strings.Contains(expression, "request.userInfo.username == "+tc.want) {
				t.Errorf("expression = %q, want the user %s", expression, tc.want)
			}
		})
	}
}
