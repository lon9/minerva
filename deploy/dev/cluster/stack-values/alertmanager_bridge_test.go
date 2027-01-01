package stackvalues

import "testing"

// ADR-0135 Decision 10: the bridge dials NotificationPlatformAdminService through the internal
// entryPoint, which only admits the peers listed in internalFrom. Listing the whole monitoring
// namespace would also admit Prometheus, Jaeger and the log collectors, so the entry is pod-scoped.
func TestAlertmanagerBridgeReachesTheInternalEntryPointFromItsOwnPodOnly(t *testing.T) {
	// Arrange
	_, tr := execRelease(t, "traefik")
	np, _ := tr["networkPolicy"].(map[string]any)
	from, _ := np["internalFrom"].([]any)

	// Act
	var scoped, wholeNamespace bool
	for _, f := range from {
		m, _ := f.(map[string]any)
		ns, _ := m["namespaceSelector"].(map[string]any)
		ml, _ := ns["matchLabels"].(map[string]any)
		if ml["kubernetes.io/metadata.name"] != "monitoring" {
			continue
		}
		pod, _ := m["podSelector"].(map[string]any)
		pl, _ := pod["matchLabels"].(map[string]any)
		if pl["app"] == "alertmanager-bridge" {
			scoped = true
		} else {
			wholeNamespace = true
		}
	}

	// Assert
	if !scoped {
		t.Error("traefik networkPolicy.internalFrom must admit app=alertmanager-bridge in monitoring")
	}
	if wholeNamespace {
		t.Error("internalFrom must not admit the whole monitoring namespace")
	}
}
