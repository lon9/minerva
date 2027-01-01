package svcgraph_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/lon9/minerva/pkg/svcgraph"
)

func hard(to string) svcgraph.Edge { return svcgraph.Edge{To: to, Kind: svcgraph.Hard} }
func soft(to string) svcgraph.Edge { return svcgraph.Edge{To: to, Kind: svcgraph.Soft} }

// ADR-0076's graph: every service hard-depends on iam.
func adr0076Graph() svcgraph.Graph {
	return svcgraph.Graph{
		"iam":         nil,
		"application": {hard("iam")},
		"registry":    {hard("iam")},
		"storage":     {hard("iam")},
		"build":       {hard("iam"), hard("application"), hard("registry"), soft("storage")},
		"release":     {hard("iam"), hard("application"), hard("build")},
		"audit":       {hard("iam"), soft("storage")},
	}
}

func TestValidate_AcceptsAnAcyclicGraph(t *testing.T) {
	if err := adr0076Graph().Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestValidate_RejectsACycleThroughSoftEdgesToo(t *testing.T) {
	// Arrange: a -> b (hard), b -> a (soft): ADR-0075 Decision 5 checks all edges.
	g := svcgraph.Graph{"a": {hard("b")}, "b": {soft("a")}}

	// Act
	err := g.Validate()

	// Assert
	if !errors.Is(err, svcgraph.ErrCycle) {
		t.Fatalf("Validate = %v, want ErrCycle", err)
	}
}

func TestValidate_RejectsASelfDependency(t *testing.T) {
	if err := (svcgraph.Graph{"a": {hard("a")}}).Validate(); !errors.Is(err, svcgraph.ErrCycle) {
		t.Fatalf("Validate = %v, want ErrCycle", err)
	}
}

func TestValidate_AllowsAnUnregisteredDependencyTarget(t *testing.T) {
	// ADR-0075 Decision 2: registration order must not matter.
	if err := (svcgraph.Graph{"a": {hard("not-yet-registered")}}).Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestDeletionStages_OrdersDependentsBeforeDependenciesWithIAMLast(t *testing.T) {
	// Arrange
	active := []string{"iam", "application", "registry", "storage", "build", "release"}

	// Act
	stages, err := adr0076Graph().DeletionStages(active)

	// Assert (ADR-0076: Release -> Build -> Application/Registry/Storage -> IAM)
	if err != nil {
		t.Fatalf("DeletionStages: %v", err)
	}
	want := [][]string{{"release"}, {"build"}, {"application", "registry", "storage"}, {"iam"}}
	if !reflect.DeepEqual(stages, want) {
		t.Fatalf("stages = %v, want %v", stages, want)
	}
}

func TestDeletionStages_IgnoresEdgesWhoseEndpointIsNotActive(t *testing.T) {
	// Arrange: build is not enabled, so registry/application are not held up by it.
	active := []string{"iam", "application", "registry"}

	// Act
	stages, err := adr0076Graph().DeletionStages(active)

	// Assert
	if err != nil {
		t.Fatalf("DeletionStages: %v", err)
	}
	want := [][]string{{"application", "registry"}, {"iam"}}
	if !reflect.DeepEqual(stages, want) {
		t.Fatalf("stages = %v, want %v", stages, want)
	}
}

func TestDeletionStages_SoftEdgesAlsoOrderDeletion(t *testing.T) {
	// Arrange: audit -(soft)-> storage, both active: audit must go first.
	stages, err := adr0076Graph().DeletionStages([]string{"iam", "audit", "storage"})

	// Assert
	if err != nil {
		t.Fatalf("DeletionStages: %v", err)
	}
	want := [][]string{{"audit"}, {"storage"}, {"iam"}}
	if !reflect.DeepEqual(stages, want) {
		t.Fatalf("stages = %v, want %v", stages, want)
	}
}

func TestDeletionStages_ReturnsNoStagesForNoActiveServices(t *testing.T) {
	stages, err := adr0076Graph().DeletionStages(nil)
	if err != nil || len(stages) != 0 {
		t.Fatalf("DeletionStages(nil) = %v, %v; want empty, nil", stages, err)
	}
}

func TestDeletionStages_FailsOnACycle(t *testing.T) {
	g := svcgraph.Graph{"a": {hard("b")}, "b": {hard("a")}}
	if _, err := g.DeletionStages([]string{"a", "b"}); !errors.Is(err, svcgraph.ErrCycle) {
		t.Fatalf("DeletionStages = %v, want ErrCycle", err)
	}
}

func TestEnableOrder_ListsMissingHardDependenciesDependenciesFirst(t *testing.T) {
	// Arrange: enabling release needs application, then build (needs application+registry), all not yet enabled.
	optIn := map[string]bool{"application": true, "registry": true, "storage": true, "build": true, "release": true}
	enabled := map[string]bool{}

	// Act
	order, err := adr0076Graph().EnableOrder("release", optIn, enabled)

	// Assert: iam is ALWAYS_ON (not in optIn) so it is skipped; soft storage is not pulled in.
	if err != nil {
		t.Fatalf("EnableOrder: %v", err)
	}
	want := []string{"application", "registry", "build", "release"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
}

func TestEnableOrder_SkipsAlreadyEnabledDependencies(t *testing.T) {
	optIn := map[string]bool{"application": true, "registry": true, "build": true}
	enabled := map[string]bool{"application": true}

	order, err := adr0076Graph().EnableOrder("build", optIn, enabled)

	if err != nil {
		t.Fatalf("EnableOrder: %v", err)
	}
	want := []string{"registry", "build"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
}

func TestEnableOrder_FailsWithTheUnregisteredDependencyName(t *testing.T) {
	g := svcgraph.Graph{"build": {hard("ghost")}}

	_, err := g.EnableOrder("build", map[string]bool{"build": true}, nil)

	var missing *svcgraph.UnregisteredDependencyError
	if !errors.As(err, &missing) || missing.Service != "ghost" {
		t.Fatalf("EnableOrder = %v, want UnregisteredDependencyError{ghost}", err)
	}
}

func TestBlockingDependents_ListsEnabledServicesThatHardDependOnTheTarget(t *testing.T) {
	enabled := map[string]bool{"application": true, "build": true, "audit": true}

	got := adr0076Graph().BlockingDependents("application", enabled)

	if !reflect.DeepEqual(got, []string{"build"}) {
		t.Fatalf("BlockingDependents = %v, want [build]", got)
	}
}

func TestBlockingDependents_IgnoresSoftDependents(t *testing.T) {
	enabled := map[string]bool{"audit": true, "build": true}

	if got := adr0076Graph().BlockingDependents("storage", enabled); len(got) != 0 {
		t.Fatalf("BlockingDependents = %v, want none (soft edges never block disable)", got)
	}
}
