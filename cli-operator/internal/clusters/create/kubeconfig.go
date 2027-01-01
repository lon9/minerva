package create

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// withServer points the kubeconfig's only cluster at server. The rest is kept as it is, and so is
// never printed: it holds the administrator's key.
func withServer(raw, server string) (string, error) {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		return "", fmt.Errorf("the node's kubeconfig cannot be read as YAML")
	}
	clusters, _ := doc["clusters"].([]any)
	if len(clusters) != 1 {
		return "", fmt.Errorf("the node's kubeconfig has %d clusters, want one", len(clusters))
	}
	entry, _ := clusters[0].(map[string]any)
	cluster, _ := entry["cluster"].(map[string]any)
	if cluster == nil {
		return "", fmt.Errorf("the node's kubeconfig has a cluster without settings")
	}
	cluster["server"] = server
	out, err := yaml.Marshal(doc)
	if err != nil {
		return "", fmt.Errorf("render the kubeconfig: %w", err)
	}
	return string(out), nil
}
