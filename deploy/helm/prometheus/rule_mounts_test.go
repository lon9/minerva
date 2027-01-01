package prometheuschart

import (
	"maps"
	"regexp"
	"slices"
	"testing"
)

// Each rule file is mounted on its own (subPath), so a ConfigMap entry without a mount is never
// loaded and its alerts never fire, although the rendered chart still contains them.
func TestPrometheusChart_EveryRuleFileIsMountedAndEveryMountHasAFile(t *testing.T) {
	key := regexp.MustCompile(`(?m)^  ([a-z0-9-]+\.yml): \|`)
	mount := regexp.MustCompile(`mountPath: /etc/prometheus/rules/([a-z0-9-]+\.yml)`)
	names := func(re *regexp.Regexp, out string) []string {
		found := map[string]bool{}
		for _, m := range re.FindAllStringSubmatch(out, -1) {
			if m[1] != "prometheus.yml" && m[1] != "alertmanager.yml" {
				found[m[1]] = true
			}
		}
		return slices.Sorted(maps.Keys(found))
	}
	for name, args := range map[string][]string{
		"defaults":                nil,
		"no platform rules":       {"--set", "platformAlerts.enabled=false"},
		"no snapshot rule":        {"--set", "backupJobAlerts.etcdSnapshot=false"},
		"no replicator rule":      {"--set", "backupJobAlerts.replicator=false"},
		"with cluster autoscaler": {"--set", "clusterAutoscaler.enabled=true"},
	} {
		t.Run(name, func(t *testing.T) {
			out := renderTemplate(t, args...)

			files, mounts := names(key, out), names(mount, out)
			if len(files) == 0 || !slices.Equal(files, mounts) {
				t.Errorf("rule files in the ConfigMap %v\nmounted %v", files, mounts)
			}
		})
	}
}
