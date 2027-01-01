package values

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// fakeKubectl records each call and the manifests piped into it. It reports every object as
// absent, so "create if absent" steps create.
const fakeKubectl = `#!/usr/bin/env bash
printf '%s\n' "$*" >>"$FAKE_CALLS"
args=" $* "
case $args in
  *" apply "*" -f - "* | *" apply -f - "*) cat >>"$FAKE_APPLIED"; printf '\n---\n' >>"$FAKE_APPLIED" ;;
  *" jsonpath="*) ;; # reading a field of an object that was just waited for
  *" get secret "* | *" get namespace "*) exit 1 ;;
esac
`

// secretsDeliveredBy runs wire.sh steps for one cluster without a cluster, and returns the
// "namespace/name" of every Secret they create, directly or through a cert-manager Certificate.
func secretsDeliveredBy(t *testing.T, steps ...string) map[string]bool {
	t.Helper()
	dir := t.TempDir()
	write := func(name, content string, mode os.FileMode) string {
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
		return file
	}
	write("kubectl", fakeKubectl, 0o700)
	write("helm", "#!/usr/bin/env bash\nexit 0\n", 0o700)
	outputs := write("outputs.json", `{"platform_domain":{"value":"`+testDomain+`"},"workload_cluster_ids":{"value":["w1"]},"nodes":{"value":{"platform":{"arch":"amd64"},"w1":{"arch":"amd64"}}}}`, 0o600)
	token := write("cf.token", "not-a-token", 0o600)
	write("kubeconfig-platform", "", 0o600)
	write("kubeconfig-w1", "", 0o600)
	calls, applied := write("calls", "", 0o600), write("applied.yaml", "", 0o600)

	for _, step := range steps {
		cmd := exec.Command("bash", append([]string{"../wire/wire.sh"}, strings.Fields(step)...)...)
		cmd.Env = append(os.Environ(),
			"PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"),
			"HOME="+dir, "XDG_STATE_HOME="+dir,
			"MINERVA_MC_STATE="+dir, "MINERVA_MC_OUTPUTS="+outputs, "MINERVA_CLOUDFLARE_TOKEN_FILE="+token,
			"MINERVA_ACME_EMAIL=test@example.invalid", "FAKE_CALLS="+calls, "FAKE_APPLIED="+applied)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("wire.sh %s: %v\n%s", step, err, out)
		}
	}

	delivered := map[string]bool{}
	log, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	namespaceFlag := regexp.MustCompile(`(?:^| )-n (\S+)`)
	// "-n NS" may sit on either side of the kind (apply_created passes it first).
	secretName := regexp.MustCompile(`create (?:-n \S+ )?secret (?:generic|tls|docker-registry) (\S+)`)
	for line := range strings.Lines(string(log)) {
		namespace, name := namespaceFlag.FindStringSubmatch(line), secretName.FindStringSubmatch(line)
		if namespace != nil && name != nil {
			delivered[namespace[1]+"/"+name[1]] = true
		}
	}
	manifests, err := os.ReadFile(applied)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range decodeObjects(t, string(manifests)) {
		if o["kind"] == "Certificate" || o["kind"] == "Secret" {
			addProducedSecret(delivered, o, "")
		}
	}
	return delivered
}

func decodeObjects(t *testing.T, manifests string) []map[string]any {
	t.Helper()
	var objects []map[string]any
	decoder := yaml.NewDecoder(strings.NewReader(manifests))
	for {
		var o map[string]any
		switch err := decoder.Decode(&o); {
		case errors.Is(err, io.EOF):
			return objects
		case err != nil:
			t.Fatalf("invalid manifest: %v", err)
		case o != nil:
			objects = append(objects, o)
		}
	}
}

func text(v any, path ...string) string {
	for _, key := range path {
		m, _ := v.(map[string]any)
		v = m[key]
	}
	s, _ := v.(string)
	return s
}

func addProducedSecret(into map[string]bool, o map[string]any, releaseNamespace string) {
	namespace := text(o, "metadata", "namespace")
	if namespace == "" {
		namespace = releaseNamespace
	}
	name := text(o, "metadata", "name")
	if o["kind"] == "Certificate" {
		name = text(o, "spec", "secretName")
	}
	into[namespace+"/"+name] = true
}

// requiredSecrets walks an object for the Secrets a Pod cannot start without: a volume, an env
// value or an envFrom that is not optional.
func requiredSecrets(v any, found func(name string)) {
	switch node := v.(type) {
	case []any:
		for _, item := range node {
			requiredSecrets(item, found)
		}
	case map[string]any:
		for key, value := range node {
			reference, _ := value.(map[string]any)
			if reference != nil && reference["optional"] != true {
				switch key {
				case "secret":
					if name := text(reference, "secretName"); name != "" {
						found(name)
					}
				case "secretKeyRef", "secretRef":
					if name := text(reference, "name"); name != "" && text(reference, "namespace") == "" {
						found(name)
					}
				}
			}
			requiredSecrets(value, found)
		}
	}
}

// A Pod that mounts a Secret nobody creates stays in ContainerCreating, and the helmfile stops at
// that release. What the charts do not render themselves, wire.sh must have delivered.
func TestEverySecretAWorkloadPodNeedsIsDelivered(t *testing.T) {
	// Arrange
	layers := renderLayers(t)
	delivered := secretsDeliveredBy(t, "mtls", "prereqs w1")
	// A workload kind of object only: a ClusterIssuer's secretRef is not a Pod's.
	podOwners := map[any]bool{"Deployment": true, "DaemonSet": true, "StatefulSet": true, "Job": true, "CronJob": true, "Pod": true}
	required := map[string]string{} // namespace/name -> release that needs it
	produced := map[string]bool{}

	// Act
	for _, r := range releasesOf(t, "releases-workload.tsv") {
		out, err := template(t, layers, "w1", r)
		if err != nil {
			t.Fatalf("%s: helm template: %v\n%s", r.Name, err, out)
		}
		for _, o := range decodeObjects(t, out) {
			namespace := text(o, "metadata", "namespace")
			if namespace == "" {
				namespace = r.Namespace
			}
			switch {
			case o["kind"] == "Secret" || o["kind"] == "Certificate":
				addProducedSecret(produced, o, r.Namespace)
			case podOwners[o["kind"]]:
				requiredSecrets(o["spec"], func(name string) { required[namespace+"/"+name] = r.Name })
			}
		}
	}

	// Assert
	if len(required) == 0 {
		t.Fatal("found no required Secret to check")
	}
	for secret, release := range required {
		if !delivered[secret] && !produced[secret] {
			t.Errorf("%s needs the Secret %s, which neither a chart nor wire.sh creates", release, secret)
		}
	}
}
