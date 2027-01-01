package manifest

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const structureHeader = "apiVersion: " + apiVersionCurrent + "\n"

func TestCheckStructure(t *testing.T) {
	t.Run("accepts stand-in values it cannot judge", func(t *testing.T) {
		// "x" is neither a digest-pinned image nor an enum value.
		body := structureHeader + `kind: Application
metadata: {name: x}
spec: {displayName: x, kind: x}
release: {image: x, configRef: x, container: {port: "1"}}
---
` + structureHeader + `kind: Config
metadata: {name: x}
spec: {data: {ANY_KEY: x}}
`
		require.NoError(t, CheckStructure(strings.NewReader(body)))
	})

	refused := map[string]struct{ body, want string }{
		"an unknown kind":                    {"kind: Aplication\nmetadata: {name: a}\n", "unknown kind"},
		"an unknown document key":            {"kind: Topic\nmetadata: {name: a}\nsepc: {}\n", "sepc"},
		"an unknown metadata key":            {"kind: Topic\nmetadata: {name: a, namespace: b}\n", "namespace"},
		"a missing name":                     {"kind: Topic\nmetadata: {}\n", "metadata.name"},
		"an Environment on a Project kind":   {"kind: Topic\nmetadata: {name: a, environment: dev}\n", "environment"},
		"an unknown spec field":              {"kind: Topic\nmetadata: {name: a}\nspec: {retention: 1}\n", "spec.retention"},
		"a spec field set by metadata":       {"kind: Topic\nmetadata: {name: a}\nspec: {projectId: b}\n", "spec.projectId"},
		"an unknown nested spec field":       {"kind: Config\nmetadata: {name: a}\nspec: {secretRefs: [{name: s, versoin: 1}]}\n", "versoin"},
		"a value where a mapping is needed":  {"kind: Config\nmetadata: {name: a}\nspec: {secretRefs: [x]}\n", "spec.secretRefs"},
		"a spec that is not a mapping":       {"kind: Topic\nmetadata: {name: a}\nspec: x\n", "spec must be a mapping"},
		"a release outside an Application":   {"kind: Topic\nmetadata: {name: a}\nrelease: {image: x}\n", "release"},
		"an unknown release key":             {"kind: Application\nmetadata: {name: a}\nrelease: {image: x, replicas: 1}\n", "replicas"},
		"an unknown release container field": {"kind: Application\nmetadata: {name: a}\nrelease: {image: x, container: {prot: 1}}\n", "prot"},
		"a release without an image":         {"kind: Application\nmetadata: {name: a}\nrelease: {}\n", "image"},
		"a refs key the kind lacks":          {"kind: Topic\nmetadata: {name: a}\nrefs: {topic: b}\n", "refs"},
		"a key written twice":                {"kind: Topic\nkind: Topic\nmetadata: {name: a}\n", "twice"},
	}
	for name, tc := range refused {
		t.Run("refuses "+name, func(t *testing.T) {
			err := CheckStructure(strings.NewReader(structureHeader + tc.body))

			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}

	t.Run("refuses another apiVersion", func(t *testing.T) {
		require.ErrorContains(t, CheckStructure(strings.NewReader("apiVersion: v0\nkind: Topic\nmetadata: {name: a}\n")), "apiVersion")
	})
}
