package prometheuschart

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const (
	apiTypesGlob   = "../../../apis/paas/v1beta1/*.go"
	usageRulesFile = "rules/project-usage-rules.yml"
)

// usageKindPattern captures the regex of each label_replace that derives the
// usage "service" label from a Pod's paas.dev/workload-kind.
var usageKindPattern = regexp.MustCompile(`"service", "[^"]*", "label_paas_dev_workload_kind", "([^"]*)"`)

// TestUsageRules_CoverEveryWorkloadKind fails when a WorkloadKind constant is
// added without teaching the usage rules about it, which would meter its Pods
// as "unknown". The kinds are read from the source so that none has to be
// listed here.
func TestUsageRules_CoverEveryWorkloadKind(t *testing.T) {
	kinds := declaredWorkloadKinds(t)
	rules, err := os.ReadFile(usageRulesFile)
	if err != nil {
		t.Fatalf("read usage rules: %v", err)
	}
	var accepted []*regexp.Regexp
	for _, m := range usageKindPattern.FindAllStringSubmatch(string(rules), -1) {
		// Prometheus anchors label_replace regexes at both ends.
		accepted = append(accepted, regexp.MustCompile("^(?:"+m[1]+")$"))
	}
	if len(accepted) == 0 {
		t.Fatalf("no workload-kind label_replace found in %s", usageRulesFile)
	}

	for name, kind := range kinds {
		covered := false
		for _, re := range accepted {
			covered = covered || re.MatchString(kind)
		}
		if !covered {
			t.Errorf("%s = %q is not mapped to a service in %s", name, kind, usageRulesFile)
		}
	}
}

// declaredWorkloadKinds returns every WorkloadKind* string constant of the API
// package, by constant name.
func declaredWorkloadKinds(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob(apiTypesGlob)
	if err != nil {
		t.Fatalf("glob api types: %v", err)
	}
	kinds := map[string]string{}
	for _, file := range files {
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse %s: %v", file, err)
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			spec, ok := n.(*ast.ValueSpec)
			if !ok {
				return true
			}
			for i, name := range spec.Names {
				if !strings.HasPrefix(name.Name, "WorkloadKind") || i >= len(spec.Values) {
					continue
				}
				lit, ok := spec.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					t.Fatalf("%s: %s is not a string literal", file, name.Name)
				}
				value, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatalf("%s: unquote %s: %v", file, name.Name, err)
				}
				kinds[name.Name] = value
			}
			return true
		})
	}
	if len(kinds) == 0 {
		t.Fatalf("no WorkloadKind constants found in %s", apiTypesGlob)
	}
	return kinds
}
