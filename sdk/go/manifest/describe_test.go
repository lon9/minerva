package manifest

import (
	"encoding/json"
	"strings"
	"testing"
)

func kindDoc(t *testing.T, k Kind) KindDoc {
	t.Helper()
	for _, d := range DescribeKinds() {
		if d.Kind == k {
			return d
		}
	}
	t.Fatalf("DescribeKinds has no %s", k)
	return KindDoc{}
}

func findField(fs []FieldDoc, name string) (FieldDoc, bool) {
	for _, f := range fs {
		if f.Name == name {
			return f, true
		}
	}
	return FieldDoc{}, false
}

func TestDescribeKinds_CoversEveryKind(t *testing.T) {
	// Arrange
	want := len(kinds)

	// Act
	got := DescribeKinds()

	// Assert
	if len(got) != want {
		t.Fatalf("DescribeKinds returned %d kinds, want %d", len(got), want)
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].Kind >= got[i].Kind {
			t.Fatalf("kinds are not sorted: %s before %s", got[i-1].Kind, got[i].Kind)
		}
	}
}

func TestDescribeKinds_ExcludesReservedFieldsAndExplainsThem(t *testing.T) {
	// Arrange / Act
	app := kindDoc(t, KindApplication)

	// Assert
	for _, reserved := range []string{"name", "projectId", "environmentId"} {
		if _, ok := findField(app.Spec, reserved); ok {
			t.Errorf("spec lists reserved field %q", reserved)
		}
	}
	if len(app.Reserved) == 0 {
		t.Error("reserved fields are not explained")
	}
	if app.Scope != "environment" {
		t.Errorf("Application scope = %q, want environment", app.Scope)
	}
	if app.Release == nil {
		t.Fatal("Application should describe its release block")
	}
}

func TestDescribeKinds_EveryKindStatesItsPurpose(t *testing.T) {
	for _, d := range DescribeKinds() {
		if strings.TrimSpace(d.Summary) == "" {
			t.Errorf("%s has no Summary", d.Kind)
		}
	}
}

func TestDescribeKinds_OnlyApplicationDescribesARelease(t *testing.T) {
	for _, d := range DescribeKinds() {
		if (d.Release != nil) != (d.Kind == KindApplication) {
			t.Errorf("%s: Release present = %v", d.Kind, d.Release != nil)
		}
	}
}

func TestDescribeKinds_ReleaseNoteSaysItSitsOutsideSpec(t *testing.T) {
	// Arrange
	rel := kindDoc(t, KindApplication).Release

	// Act
	note := rel.Note

	// Assert: a model that nests release under spec fails with unknown field "release".
	if !strings.Contains(note, "top-level") || !strings.Contains(note, "not inside spec") {
		t.Errorf("release note must state its position, got %q", note)
	}
}

func TestDescribeKinds_ReleaseNamesTheKeysParseReleaseAccepts(t *testing.T) {
	// Arrange
	rel := kindDoc(t, KindApplication).Release

	// Act: a release written from the description must parse.
	_, err := parseRelease(map[string]any{
		"image":     "registry.example.com/a@sha256:" + strings.Repeat("a", 64),
		"container": map[string]any{"port": 8080},
	}, KindApplication)

	// Assert
	if err != nil {
		t.Fatalf("release built from the documented keys does not parse: %v", err)
	}
	var got []string
	for _, f := range rel.Fields {
		got = append(got, f.Name)
	}
	for _, want := range []string{"image", "configRef", "rolloutStrategy", "container"} {
		if _, ok := findField(rel.Fields, want); !ok {
			t.Errorf("release does not describe %q (has %v)", want, got)
		}
	}
	if image, _ := findField(rel.Fields, "image"); !image.Required {
		t.Error("release.image must be marked required")
	}
	container, _ := findField(rel.Fields, "container")
	if _, ok := findField(container.Fields, "port"); !ok {
		t.Errorf("release.container does not describe port: %+v", container.Fields)
	}
	if !strings.Contains(rel.Note, "sha256") {
		t.Errorf("release note must say the image is pinned by digest: %q", rel.Note)
	}
}

func TestDescribeKinds_NamesFieldsAsAcceptedInYAML(t *testing.T) {
	// Arrange / Act
	cfg := kindDoc(t, KindConfig)

	// Assert: the lowerCamelCase protojson name is what a manifest uses.
	if _, ok := findField(cfg.Spec, "secretRefs"); !ok {
		t.Errorf("Config spec has no secretRefs: %+v", cfg.Spec)
	}
	if _, ok := findField(cfg.Spec, "secrets"); ok {
		t.Error("Config spec must not list secrets: values are never written in a manifest")
	}
}

func TestDescribeKinds_DescribesRefsAndGroups(t *testing.T) {
	// Arrange / Act
	sub := kindDoc(t, KindSubscription)
	dom := kindDoc(t, KindCustomDomain)

	// Assert
	if sub.Refs["topic"] != KindTopic {
		t.Errorf("Subscription refs = %v, want topic -> Topic", sub.Refs)
	}
	if sub.Scope != "project" {
		t.Errorf("Subscription scope = %q, want project", sub.Scope)
	}
	if len(dom.RefGroups) != 1 || len(dom.RefGroups[0]) != 2 {
		t.Errorf("CustomDomain refGroups = %v, want one group of application/function", dom.RefGroups)
	}
}

func TestDescribeKinds_DescribesEnumsAndNestedMessages(t *testing.T) {
	// Arrange / Act
	var sawEnum, sawNested bool
	var walk func(fs []FieldDoc)
	walk = func(fs []FieldDoc) {
		for _, f := range fs {
			if len(f.Values) > 0 {
				sawEnum = true
			}
			if len(f.Fields) > 0 {
				sawNested = true
				walk(f.Fields)
			}
		}
	}
	for _, d := range DescribeKinds() {
		walk(d.Spec)
	}

	// Assert
	if !sawEnum || !sawNested {
		t.Errorf("enum=%v nested=%v, want both described somewhere", sawEnum, sawNested)
	}
}

func TestDescribeKinds_IsBoundedAndSerializable(t *testing.T) {
	// Arrange / Act
	b, err := json.Marshal(DescribeKinds())

	// Assert
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > 200_000 {
		t.Errorf("description is %d bytes: too large to hand to a model", len(b))
	}
	if strings.Contains(string(b), "secrets\"") && strings.Contains(string(b), `"name":"secrets"`) {
		t.Error("a secrets field leaked into the description")
	}
}

func TestDescribeKinds_FieldDescriptionComesFromTheProtoAnnotation(t *testing.T) {
	// Arrange
	rel := kindDoc(t, KindApplication).Release
	container, ok := findField(rel.Fields, "container")
	if !ok {
		t.Fatal("release has no container")
	}

	// Act: any field below release that the proto annotates.
	var described int
	var walk func(fs []FieldDoc)
	walk = func(fs []FieldDoc) {
		for _, f := range fs {
			if f.Description != "" {
				described++
			}
			walk(f.Fields)
		}
	}
	walk(container.Fields)

	// Assert
	if described == 0 {
		t.Error("no field under release.container carries a Description from (paas.mcp.v1.field)")
	}
}

func TestDescribeKinds_RefsNoteSaysRefsSitsOutsideSpec(t *testing.T) {
	for _, d := range DescribeKinds() {
		// Arrange
		hasRefs := len(d.Refs) > 0

		// Act
		note := d.RefsNote

		// Assert: a model that writes a reference inside spec fails with unknown field.
		if hasRefs && (!strings.Contains(note, "top-level") || !strings.Contains(note, "not inside spec")) {
			t.Errorf("%s: RefsNote must state where refs sits, got %q", d.Kind, note)
		}
		if !hasRefs && note != "" {
			t.Errorf("%s: has no refs but RefsNote = %q", d.Kind, note)
		}
	}
}

func TestDescribeKinds_JobSummaryStatesItCannotTakeAnExternalImage(t *testing.T) {
	// Arrange / Act
	var summary string
	for _, d := range DescribeKinds() {
		if d.Kind == KindJob {
			summary = d.Summary
		}
	}

	// Assert: without this the model searches for an image field that does not exist.
	if !strings.Contains(summary, "no field for an image") {
		t.Errorf("Job summary must say the manifest cannot set its image, got %q", summary)
	}
}
