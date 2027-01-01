package seaweedfschart

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// renderAny renders the chart and returns every document as a generic map, for the
// objects k8sObject does not model (CronJob, Role).
func renderAny(t *testing.T, sets map[string]string) []map[string]any {
	t.Helper()
	out, err := helmTemplate(sets)
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	var docs []map[string]any
	for _, raw := range strings.Split(out, "\n---") {
		var m map[string]any
		if err := yaml.Unmarshal([]byte(raw), &m); err != nil {
			t.Fatalf("unmarshal %q: %v", raw, err)
		}
		if m["kind"] != nil {
			docs = append(docs, m)
		}
	}
	return docs
}

func findAny(docs []map[string]any, kind, name string) map[string]any {
	for _, d := range docs {
		meta, _ := d["metadata"].(map[string]any)
		if d["kind"] == kind && meta["name"] == name {
			return d
		}
	}
	return nil
}

func snapshotSets() map[string]string {
	sets := baseSets()
	sets["filer.snapshot.enabled"] = "true"
	sets["filer.snapshot.image.repository"] = "registry.example/kubectl"
	sets["filer.snapshot.image.tag"] = "1.0"
	return sets
}

func cronPod(cron map[string]any) map[string]any {
	return cron["spec"].(map[string]any)["jobTemplate"].(map[string]any)["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
}

func cronScript(cron map[string]any) string {
	c := cronPod(cron)["containers"].([]any)[0].(map[string]any)
	args := c["args"].([]any)
	return args[len(args)-1].(string)
}

func TestFilerSnapshotIsOffByDefault(t *testing.T) {
	// Arrange / Act
	docs := renderAny(t, baseSets())

	// Assert
	if findAny(docs, "CronJob", "seaweedfs-filer-snapshot") != nil {
		t.Error("the snapshot CronJob is rendered although filer.snapshot.enabled is false")
	}
}

func TestFilerSnapshotRendersACronJobThatSnapshotsTheFilerPVCAndKeepsTheLatest(t *testing.T) {
	// Arrange
	sets := snapshotSets()
	sets["filer.snapshot.schedule"] = "5 * * * *"
	sets["filer.snapshot.keep"] = "7"
	sets["filer.snapshot.volumeSnapshotClassName"] = "csi-snap"

	// Act
	docs := renderAny(t, sets)

	// Assert
	cron := findAny(docs, "CronJob", "seaweedfs-filer-snapshot")
	if cron == nil {
		t.Fatal("no CronJob seaweedfs-filer-snapshot rendered")
	}
	if got := cron["spec"].(map[string]any)["schedule"]; got != "5 * * * *" {
		t.Errorf("schedule = %v", got)
	}
	script := cronScript(cron)
	for _, want := range []string{
		"persistentVolumeClaimName: data-seaweedfs-filer-0",
		"volumeSnapshotClassName: csi-snap",
		"namespace: paas-storage",
		"k=7",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script lacks %q:\n%s", want, script)
		}
	}
}

func TestFilerSnapshotCronJobIsHardenedAndNeverOverlaps(t *testing.T) {
	// Arrange / Act
	docs := renderAny(t, snapshotSets())

	// Assert
	cron := findAny(docs, "CronJob", "seaweedfs-filer-snapshot")
	if cron == nil {
		t.Fatal("no CronJob rendered")
	}
	if p := cron["spec"].(map[string]any)["concurrencyPolicy"]; p != "Forbid" {
		t.Errorf("concurrencyPolicy = %v, want Forbid", p)
	}
	pod := cronPod(cron)
	if pod["serviceAccountName"] != "seaweedfs-filer-snapshot" {
		t.Errorf("serviceAccountName = %v", pod["serviceAccountName"])
	}
	c := pod["containers"].([]any)[0].(map[string]any)
	if c["image"] != "registry.example/kubectl:1.0" {
		t.Errorf("image = %v", c["image"])
	}
	sc := c["securityContext"].(map[string]any)
	if sc["readOnlyRootFilesystem"] != true || sc["allowPrivilegeEscalation"] != false {
		t.Errorf("container securityContext = %v", sc)
	}
}

func TestFilerSnapshotRoleIsLimitedToVolumeSnapshotsInItsNamespace(t *testing.T) {
	// Arrange / Act
	docs := renderAny(t, snapshotSets())

	// Assert
	role := findAny(docs, "Role", "seaweedfs-filer-snapshot")
	if role == nil {
		t.Fatal("no Role rendered")
	}
	rules := role["rules"].([]any)
	if len(rules) != 1 {
		t.Fatalf("rules = %v, want exactly one", rules)
	}
	rule := rules[0].(map[string]any)
	if g := rule["apiGroups"].([]any); len(g) != 1 || g[0] != "snapshot.storage.k8s.io" {
		t.Errorf("apiGroups = %v", g)
	}
	if r := rule["resources"].([]any); len(r) != 1 || r[0] != "volumesnapshots" {
		t.Errorf("resources = %v", r)
	}
	if findAny(docs, "RoleBinding", "seaweedfs-filer-snapshot") == nil {
		t.Error("no RoleBinding rendered")
	}
	if findAny(docs, "ServiceAccount", "seaweedfs-filer-snapshot") == nil {
		t.Error("no ServiceAccount rendered")
	}
}

func TestFilerSnapshotRefusesAnInvalidConfiguration(t *testing.T) {
	cases := map[string]func(map[string]string){
		"without an image":      func(s map[string]string) { delete(s, "filer.snapshot.image.repository") },
		"keep below one":        func(s map[string]string) { s["filer.snapshot.keep"] = "0" },
		"with a postgres store": func(s map[string]string) { s["filer.metadataStore.type"] = "postgres" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			sets := snapshotSets()
			mutate(sets)

			// Act
			_, err := helmTemplate(sets)

			// Assert
			if err == nil {
				t.Fatal("rendered an invalid snapshot configuration")
			}
		})
	}
}
