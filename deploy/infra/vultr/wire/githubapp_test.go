package wire_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const testGitHubWebhookSecret = "test-webhook-secret-value"

// writeGitHubAppOverlay runs the dev stack's write_github_app_overlay (wire.sh prereqs uses the
// same function) with a github-app.env of the given extra lines and a kubectl that only records.
// It returns the overlay directory and the recorded kubectl calls.
func writeGitHubAppOverlay(t *testing.T, state string, extra ...string) (string, string) {
	t.Helper()
	bin, calls := t.TempDir(), filepath.Join(t.TempDir(), "calls")
	fake := "#!/bin/sh\necho \"$*\" >>" + calls + "\ncase \"$*\" in *'apply -f -'*) cat >/dev/null ;; esac\n"
	if err := os.WriteFile(filepath.Join(bin, "kubectl"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(state, "key.pem")
	env := strings.Join(append([]string{
		"GITHUB_APP_ID=1", "GITHUB_APP_SLUG=minerva-test", "GITHUB_APP_CLIENT_ID=Iv1.test",
		"GITHUB_APP_CLIENT_SECRET=client-secret", "GITHUB_APP_PRIVATE_KEY_FILE=" + key,
	}, extra...), "\n") + "\n"
	for path, body := range map[string]string{key: "pem", filepath.Join(state, "github-app.env"): env} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("bash", "-c", `STACK_LIB_ONLY=1 . ../../../dev/cluster/stack.sh; write_github_app_overlay; echo "overlays=$OVERLAYS"`)
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"DEV_CLUSTER_STATE_DIR="+state, "DEV_CLUSTER_KUBECONFIG="+state+"/none")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("write_github_app_overlay: %v\n%s", err, out)
	}
	_, overlays, found := strings.Cut(strings.TrimSpace(string(out)), "overlays=")
	if !found {
		t.Fatalf("no overlay directory in:\n%s", out)
	}
	recorded, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	return overlays, string(recorded)
}

// /webhooks/github-app is served only when application-webhook has the App's webhook secret
// (ADR-0121): configuring the App must turn on the receiver as well as application-admin.
func TestGitHubAppOverlayTurnsOnTheWebhookReceiver(t *testing.T) {
	// Act
	overlays, calls := writeGitHubAppOverlay(t, t.TempDir(), "GITHUB_APP_WEBHOOK_SECRET="+testGitHubWebhookSecret)

	// Assert
	overlay := filepath.Join(overlays, "application-webhook", "github-app.yaml")
	if strings.Contains(mustRead(t, overlay), testGitHubWebhookSecret) {
		t.Error("the overlay carries the webhook secret; it belongs in the Secret only")
	}
	if want := "-n paas-system create secret generic application-webhook-github-app"; !strings.Contains(calls, want) {
		t.Errorf("no Secret in the release's Namespace (want %q):\n%s", want, calls)
	}
	// The value goes through a file, never an argument.
	if !strings.Contains(calls, "--from-file=webhook-secret=") || strings.Contains(calls, testGitHubWebhookSecret) {
		t.Errorf("the Secret must hold the key the chart reads, without the value in the arguments:\n%s", calls)
	}
	out, err := exec.Command("helm", "template", "application-webhook", "../../../helm/application-webhook",
		"-f", "../../../dev/cluster/stack-values/application-webhook.yaml", "-f", overlay).CombinedOutput()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, want := range []string{"APPLICATION_WEBHOOK_GITHUB_APP_WEBHOOK_SECRET_REF", `name: "application-webhook-github-app"`, `value: "paas-system"`} {
		if !strings.Contains(string(out), want) {
			t.Errorf("the rendered receiver lacks %q", want)
		}
	}
}

// Without a webhook secret (a stack GitHub cannot reach) the App still works for builds; an
// overlay left by an earlier run must not keep pointing the receiver at a Secret.
func TestGitHubAppOverlayLeavesTheWebhookReceiverOffWithoutItsSecret(t *testing.T) {
	// Arrange
	state := t.TempDir()
	writeGitHubAppOverlay(t, state, "GITHUB_APP_WEBHOOK_SECRET="+testGitHubWebhookSecret)

	// Act
	overlays, calls := writeGitHubAppOverlay(t, state)

	// Assert
	if _, err := os.Stat(filepath.Join(overlays, "application-webhook", "github-app.yaml")); !os.IsNotExist(err) {
		t.Errorf("the receiver's overlay is still there (stat: %v)", err)
	}
	if strings.Contains(calls, "application-webhook-github-app") {
		t.Errorf("a webhook Secret was written without a secret:\n%s", calls)
	}
	mustRead(t, filepath.Join(overlays, "application-admin", "github-app.yaml"))
}

// GitHubInstallation objects live in the Platform cluster's paas-system (ADR-0121), so the
// Platform's own RBAC must grant them although it grants no tenant component.
func TestPlatformRBACGrantsTheGitHubInstallationLinks(t *testing.T) {
	// Act
	out := renderRBACManifests(t, "-f", overlayFile(t, render(t, `mc_platform_values workload-rbac mc.example.com`)))

	// Assert
	got := map[string]string{}
	for _, doc := range docs(t, out) {
		if doc["kind"] != "RoleBinding" {
			continue
		}
		meta := doc["metadata"].(map[string]any)
		// The storage Roles are TestPlatformRBACGrantsOnlyStorageAndCreatesNoServiceAccount's.
		if isStorageRole(meta["name"]) {
			continue
		}
		subject := doc["subjects"].([]any)[0].(map[string]any)
		if meta["namespace"] != "paas-system" || subject["kind"] != "ServiceAccount" {
			t.Errorf("RoleBinding %v: namespace %v, subject %v", meta["name"], meta["namespace"], subject)
		}
		got[meta["name"].(string)] = subject["namespace"].(string) + "/" + subject["name"].(string)
	}
	// The subjects are where the helmfile installs the two releases.
	want := map[string]string{
		"application-admin-github-installations":   "application/application-admin",
		"application-webhook-github-installations": "paas-system/application-webhook",
	}
	for name, subject := range want {
		if got[name] != subject {
			t.Errorf("RoleBinding %s binds %q, want %q (all: %v)", name, got[name], subject, got)
		}
	}
	var roles []string
	for _, doc := range docs(t, out) {
		if doc["kind"] != "Role" || isStorageRole(doc["metadata"].(map[string]any)["name"]) {
			continue
		}
		roles = append(roles, doc["metadata"].(map[string]any)["name"].(string))
		for _, rule := range doc["rules"].([]any) {
			if resources := rule.(map[string]any)["resources"].([]any); !slices.Equal(resources, []any{"githubinstallations"}) {
				t.Errorf("Role %v grants %v, want githubinstallations only", roles[len(roles)-1], resources)
			}
		}
	}
	if len(roles) != len(want) {
		t.Errorf("Roles = %v, want the two installation Roles only", roles)
	}
}

func renderRBACManifests(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("helm", append([]string{"template", "workload-rbac", "../../../helm/workload-rbac", "--namespace", "paas-system"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	return string(out)
}

func isStorageRole(name any) bool {
	return name == "storage-cell-secret-reader" || name == "storage-admin-leases"
}
