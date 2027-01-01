package v1beta1_test

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/yaml"
)

var pascalCase = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)

// foreignVocabulary lists the enum fields whose values another system defines.
// They keep that system's spelling (ADR-0184).
var foreignVocabulary = map[string]string{
	"extensions":          "the names PostgreSQL gives its extensions",
	"evictionPolicy":      "Valkey's maxmemory-policy",
	"key":                 "the keys of the credential Secrets",
	"plan":                "the plan names of the API and the price list",
	"repositorySelection": "GitHub's own answer",
	"version":             "PostgreSQL's major versions",
}

// Every enum value of a CRD is PascalCase, so one written by hand can be
// guessed from the others (ADR-0184).
func TestCRDEnumValuesArePascalCase(t *testing.T) {
	files, err := filepath.Glob("../../../config/crd/bases/*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no CRDs found: %v", err)
	}
	used := map[string]bool{}
	enums := 0
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var crd apiextensionsv1.CustomResourceDefinition
		if err := yaml.Unmarshal(raw, &crd); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for _, version := range crd.Spec.Versions {
			walkEnums(version.Schema.OpenAPIV3Schema, "", func(field string, values []string) {
				enums++
				if _, ok := foreignVocabulary[field]; ok {
					used[field] = true
					return
				}
				if i := slices.IndexFunc(values, func(v string) bool { return !pascalCase.MatchString(v) }); i >= 0 {
					t.Errorf("%s: %s allows %q, want PascalCase", crd.Name, field, values[i])
				}
			})
		}
	}
	if enums == 0 {
		t.Fatal("no enum was checked")
	}
	for field := range foreignVocabulary {
		if !used[field] {
			t.Errorf("foreignVocabulary lists %q, which no CRD has", field)
		}
	}
}

func walkEnums(schema *apiextensionsv1.JSONSchemaProps, field string, visit func(string, []string)) {
	if schema == nil {
		return
	}
	if len(schema.Enum) > 0 {
		values := make([]string, 0, len(schema.Enum))
		for _, raw := range schema.Enum {
			var value string
			if err := yaml.Unmarshal(raw.Raw, &value); err == nil {
				values = append(values, value)
			}
		}
		visit(field, values)
	}
	for name := range schema.Properties {
		child := schema.Properties[name]
		walkEnums(&child, name, visit)
	}
	if schema.Items != nil {
		walkEnums(schema.Items.Schema, field, visit)
	}
	if schema.AdditionalProperties != nil {
		walkEnums(schema.AdditionalProperties.Schema, field, visit)
	}
}
