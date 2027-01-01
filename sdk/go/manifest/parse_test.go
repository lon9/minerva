package manifest_test

import (
	"strings"
	"testing"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	"github.com/lon9/minerva/sdk/go/manifest"
)

func TestParse_AcceptsAMultiDocumentManifest(t *testing.T) {
	// Arrange
	src := `
apiVersion: minerva.dev/v1
kind: Application
metadata:
  name: api
  project: shop
  environment: prod
spec:
  displayName: Shop API
  scaling:
    minReplicas: 2
---
apiVersion: minerva.dev/v1
kind: Config
metadata:
  name: api-config
spec:
  data:
    LOG_LEVEL: info
  secretRefs:
    - {name: B_KEY, secret: b, version: 2}
    - {name: A_KEY, secret: a, version: 1}
`

	// Act
	got, err := manifest.Parse(strings.NewReader(src))

	// Assert
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	app := got[0]
	if app.Kind != manifest.KindApplication || app.Metadata.Name != "api" ||
		app.Metadata.Project != "shop" || app.Metadata.Environment != "prod" {
		t.Errorf("application resource = %+v", app)
	}
	req, ok := app.Spec.(*applicationv1.CreateApplicationRequest)
	if !ok {
		t.Fatalf("spec type = %T, want *CreateApplicationRequest", app.Spec)
	}
	if req.GetDisplayName() != "Shop API" || req.GetScaling().GetMinReplicas() != 2 {
		t.Errorf("spec = %v", req)
	}
	cfg, ok := got[1].Spec.(*configv1.CreateConfigRevisionRequest)
	if !ok {
		t.Fatalf("spec type = %T, want *CreateConfigRevisionRequest", got[1].Spec)
	}
	if cfg.GetData()["LOG_LEVEL"] != "info" || len(cfg.GetSecretRefs()) != 2 || cfg.GetSecretRefs()[0].GetName() != "A_KEY" {
		t.Errorf("config spec = %v", cfg)
	}
}

func TestParse_ToleratesEmptyDocuments(t *testing.T) {
	// Arrange
	src := "---\n---\napiVersion: minerva.dev/v1\nkind: Environment\nmetadata:\n  name: prod\n---\n"

	// Act
	got, err := manifest.Parse(strings.NewReader(src))

	// Assert
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(got) != 1 || got[0].Kind != manifest.KindEnvironment {
		t.Fatalf("got = %+v", got)
	}
}

func TestParse_RejectsInvalidManifests(t *testing.T) {
	hdr := "apiVersion: minerva.dev/v1\n"
	tests := []struct {
		name    string
		src     string
		wantErr string
	}{
		{"malformed yaml", "kind: [", "document 1"},
		{"missing apiVersion", "kind: Application\nmetadata:\n  name: api\n", "apiVersion"},
		{"unsupported apiVersion", "apiVersion: v2\nkind: Application\nmetadata:\n  name: api\n", "apiVersion"},
		{"missing kind", hdr + "metadata:\n  name: api\n", "kind"},
		{"unknown kind", hdr + "kind: Widget\nmetadata:\n  name: x\n", `unknown kind "Widget"`},
		{"missing name", hdr + "kind: Application\nmetadata: {}\n", "metadata.name"},
		{"uppercase name", hdr + "kind: Application\nmetadata:\n  name: Api\n", "metadata.name"},
		{"name starting with a digit", hdr + "kind: Function\nmetadata:\n  name: 1fn\n", "metadata.name"},
		{"name over 40 characters", hdr + "kind: Job\nmetadata:\n  name: " + strings.Repeat("a", 41) + "\n", "metadata.name"},
		{"unknown top-level field", hdr + "kind: Application\nmetadata:\n  name: api\nextra: 1\n", "extra"},
		{"unknown metadata field", hdr + "kind: Application\nmetadata:\n  name: api\n  team: x\n", "team"},
		{"unknown spec field", hdr + "kind: Application\nmetadata:\n  name: api\nspec:\n  nope: 1\n", "spec"},
		{"wrong spec type", hdr + "kind: Application\nmetadata:\n  name: api\nspec:\n  scaling: 3\n", "spec"},
		{"spec sets a reserved identity field", hdr + "kind: Application\nmetadata:\n  name: api\nspec:\n  name: other\n", "metadata"},
		{"spec sets projectId", hdr + "kind: Application\nmetadata:\n  name: api\nspec:\n  projectId: p\n", "metadata"},
		{"config writes secret values", hdr + "kind: Config\nmetadata:\n  name: c\nspec:\n  secrets:\n    K: v\n", "spec"},
		{"environment on a project-scoped kind", hdr + "kind: Topic\nmetadata:\n  name: t\n  environment: prod\n", "environment"},
		{"duplicate resource", hdr + "kind: Job\nmetadata:\n  name: j\n---\n" + hdr + "kind: Job\nmetadata:\n  name: j\n", "duplicate"},
		{"application and function share a name", hdr + "kind: Application\nmetadata:\n  name: x\n---\n" + hdr + "kind: Function\nmetadata:\n  name: x\n", "duplicate"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			_, err := manifest.Parse(strings.NewReader(tt.src))

			// Assert
			if err == nil {
				t.Fatal("Parse succeeded, want an error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %q, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestParse_AllowsTheSameNameAcrossEnvironmentsAndKinds(t *testing.T) {
	// Arrange
	src := `
apiVersion: minerva.dev/v1
kind: Application
metadata: {name: api, environment: prod}
---
apiVersion: minerva.dev/v1
kind: Application
metadata: {name: api, environment: staging}
---
apiVersion: minerva.dev/v1
kind: Job
metadata: {name: api, environment: prod}
`

	// Act
	got, err := manifest.Parse(strings.NewReader(src))

	// Assert
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(got) != 3 {
		t.Errorf("len = %d, want 3", len(got))
	}
}

func TestParse_ReportsEveryBadDocument(t *testing.T) {
	// Arrange
	src := "apiVersion: minerva.dev/v1\nkind: Widget\nmetadata: {name: a}\n---\napiVersion: minerva.dev/v1\nkind: Gadget\nmetadata: {name: b}\n"

	// Act
	_, err := manifest.Parse(strings.NewReader(src))

	// Assert
	if err == nil || !strings.Contains(err.Error(), "document 1") || !strings.Contains(err.Error(), "document 2") {
		t.Fatalf("error = %v, want both documents reported", err)
	}
}

func TestParse_RefusesValueFrom(t *testing.T) {
	// Act
	_, err := manifest.Parse(strings.NewReader("apiVersion: minerva.dev/v1\nkind: Config\nmetadata:\n  name: app\nvalueFrom:\n  API_KEY:\n    env: E\n"))

	// Assert
	if err == nil || !strings.Contains(err.Error(), "valueFrom") {
		t.Errorf("error = %v, want valueFrom to be reported as unknown", err)
	}
}

const volumeDoc = `apiVersion: minerva.dev/v1
kind: Volume
metadata:
  name: data
  project: shop
  environment: prod
spec:
  %s
`

func TestParse_Volume(t *testing.T) {
	// Arrange
	src := strings.Replace(volumeDoc, "%s", "displayName: Data\n  sizeGb: 5\n  deletionProtection: false", 1)

	// Act
	rs, err := manifest.Parse(strings.NewReader(src))

	// Assert
	if err != nil || len(rs) != 1 {
		t.Fatalf("Parse: %v, %d resources", err, len(rs))
	}
	spec := rs[0].Spec.(*applicationv1.CreateVolumeRequest)
	if spec.GetSizeGb() != 5 || spec.DeletionProtection == nil || spec.GetDeletionProtection() {
		t.Fatalf("spec = %v, want sizeGb 5 and an explicit deletionProtection false", spec)
	}
}

func TestParse_VolumeRejectsAReservedField(t *testing.T) {
	// Arrange
	src := strings.Replace(volumeDoc, "%s", "name: other\n  sizeGb: 5", 1)

	// Act
	_, err := manifest.Parse(strings.NewReader(src))

	// Assert
	if err == nil {
		t.Fatal("name belongs in metadata, not spec")
	}
}
