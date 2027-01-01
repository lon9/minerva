package stackvalues

import (
	"os"
	"strings"
	"testing"
)

// A release that dials Traefik's internal entryPoint has to be admitted by
// Traefik's NetworkPolicy, or its calls time out only inside the cluster.
func TestEveryCallerOfTheInternalEntryPointIsAdmitted(t *testing.T) {
	_, traefik := execRelease(t, "traefik")
	from, _ := lookupAny(traefik, "networkPolicy.internalFrom").([]any)
	admitted := map[string]bool{}
	for _, peer := range from {
		m, _ := peer.(map[string]any)
		labels, _ := lookupAny(m, "namespaceSelector.matchLabels").(map[string]any)
		name, _ := labels["kubernetes.io/metadata.name"].(string)
		admitted[name] = true
	}

	for _, r := range loadReleases(t) {
		if r.name == "traefik" {
			continue
		}
		raw, err := os.ReadFile(r.name + ".yaml")
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "traefik-internal.traefik.svc.cluster.local:8001") && !admitted[r.namespace] {
			t.Errorf("%s dials the internal entryPoint, but namespace %q is not in traefik's networkPolicy.internalFrom", r.name, r.namespace)
		}
	}
}
