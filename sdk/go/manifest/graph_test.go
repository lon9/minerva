package manifest_test

import (
	"strings"
	"testing"

	"github.com/lon9/minerva/sdk/go/manifest"
)

func mustParse(t *testing.T, src string) []manifest.Resource {
	t.Helper()
	rs, err := manifest.Parse(strings.NewReader(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return rs
}

func orderNames(rs []manifest.Resource) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = string(r.Kind) + "/" + r.Metadata.Name
	}
	return out
}

func indexOf(names []string, want string) int {
	for i, n := range names {
		if n == want {
			return i
		}
	}
	return -1
}

func TestParse_ReadsRefsOutsideSpec(t *testing.T) {
	// Arrange
	src := `
apiVersion: minerva.dev/v1
kind: Subscription
metadata: {name: orders-sub, project: shop}
refs: {topic: orders}
`

	// Act
	rs := mustParse(t, src)

	// Assert
	if got := rs[0].Refs["topic"]; got != "orders" {
		t.Errorf("Refs[topic] = %q, want orders", got)
	}
}

func TestParse_RejectsBadRefs(t *testing.T) {
	cases := map[string]string{
		"subscription without topic": `
apiVersion: minerva.dev/v1
kind: Subscription
metadata: {name: s, project: shop}
`,
		"unknown ref key": `
apiVersion: minerva.dev/v1
kind: Subscription
metadata: {name: s, project: shop}
refs: {topic: t, queue: q}
`,
		"domain with both targets": `
apiVersion: minerva.dev/v1
kind: CustomDomain
metadata: {name: d, project: shop, environment: prod}
refs: {application: a, function: f}
`,
		"domain with neither target": `
apiVersion: minerva.dev/v1
kind: CustomDomain
metadata: {name: d, project: shop, environment: prod}
`,
		"refs on a kind without refs": `
apiVersion: minerva.dev/v1
kind: Topic
metadata: {name: t, project: shop}
refs: {topic: x}
`,
		"empty ref value": `
apiVersion: minerva.dev/v1
kind: Subscription
metadata: {name: s, project: shop}
refs: {topic: ""}
`,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			_, err := manifest.Parse(strings.NewReader(src))

			// Assert
			if err == nil {
				t.Fatal("Parse succeeded, want error")
			}
		})
	}
}

func TestOrder_PlacesDependenciesBeforeDependents(t *testing.T) {
	// Arrange: declared in the worst order for a naive pass.
	rs := mustParse(t, `
apiVersion: minerva.dev/v1
kind: CustomDomain
metadata: {name: www, project: shop, environment: prod}
refs: {application: api}
---
apiVersion: minerva.dev/v1
kind: Subscription
metadata: {name: orders-sub, project: shop}
refs: {topic: orders}
---
apiVersion: minerva.dev/v1
kind: Application
metadata: {name: api, project: shop, environment: prod}
---
apiVersion: minerva.dev/v1
kind: Topic
metadata: {name: orders, project: shop}
---
apiVersion: minerva.dev/v1
kind: Environment
metadata: {name: prod, project: shop}
`)

	// Act
	got, err := manifest.Order(rs)

	// Assert
	if err != nil {
		t.Fatalf("Order: %v", err)
	}
	names := orderNames(got)
	for _, edge := range [][2]string{
		{"Environment/prod", "Application/api"},
		{"Application/api", "CustomDomain/www"},
		{"Topic/orders", "Subscription/orders-sub"},
	} {
		if indexOf(names, edge[0]) >= indexOf(names, edge[1]) {
			t.Errorf("%s must come before %s: %v", edge[0], edge[1], names)
		}
	}
}

func TestOrder_KeepsDocumentOrderAmongIndependentResources(t *testing.T) {
	// Arrange
	rs := mustParse(t, `
apiVersion: minerva.dev/v1
kind: Topic
metadata: {name: b, project: shop}
---
apiVersion: minerva.dev/v1
kind: Topic
metadata: {name: a, project: shop}
`)

	// Act
	got, err := manifest.Order(rs)

	// Assert
	if err != nil {
		t.Fatalf("Order: %v", err)
	}
	if names := orderNames(got); names[0] != "Topic/b" || names[1] != "Topic/a" {
		t.Errorf("order = %v, want document order", names)
	}
}

func TestOrder_TreatsUndeclaredTargetsAsExistingResources(t *testing.T) {
	// Arrange: the Topic and Environment are not in the manifest.
	rs := mustParse(t, `
apiVersion: minerva.dev/v1
kind: Subscription
metadata: {name: s, project: shop}
refs: {topic: existing}
---
apiVersion: minerva.dev/v1
kind: Application
metadata: {name: api, project: shop, environment: prod}
`)

	// Act
	got, err := manifest.Order(rs)

	// Assert
	if err != nil || len(got) != 2 {
		t.Fatalf("Order = %v, %v; want both resources and no error", orderNames(got), err)
	}
}

func TestOrder_DoesNotLinkResourcesOfOtherScopes(t *testing.T) {
	// Arrange: same names in different environments must not depend on each other.
	rs := mustParse(t, `
apiVersion: minerva.dev/v1
kind: CustomDomain
metadata: {name: www, project: shop, environment: stg}
refs: {application: api}
---
apiVersion: minerva.dev/v1
kind: Application
metadata: {name: api, project: shop, environment: prod}
`)

	// Act
	got, err := manifest.Order(rs)

	// Assert
	if err != nil {
		t.Fatalf("Order: %v", err)
	}
	if names := orderNames(got); names[0] != "CustomDomain/www" {
		t.Errorf("order = %v, want document order (no edge across environments)", names)
	}
}

func TestOrder_ReportsCycles(t *testing.T) {
	// Arrange: no manifest kind can form a cycle today, so exercise the
	// detection through the exported test seam.
	deps := [][]int{{1}, {2}, {0}, {}}

	// Act
	_, err := manifest.TopoSortForTest(deps)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("err = %v, want a cycle error", err)
	}
}
