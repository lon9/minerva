package prometheuschart

import "testing"

func federationJob(cfg prometheusConfig, name string) (scrapeConfig, bool) {
	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName == name {
			return sc, true
		}
	}
	return scrapeConfig{}, false
}

func TestPrometheusChart_HasNoFederationJobByDefault(t *testing.T) {
	// Arrange / Act
	cfg := renderPrometheusConfig(t)

	// Assert
	if _, ok := federationJob(cfg, "federate-storage"); ok {
		t.Error("a federation job is rendered although values.federations is empty")
	}
}

func TestPrometheusChart_FederatesTheConfiguredSeriesFromAnotherClusterKeepingItsLabels(t *testing.T) {
	// Arrange
	sets := []string{
		"--set-json", `federations=[{"job":"federate-storage","target":"prometheus.storage.example:443","scheme":"https","match":["{job=\"seaweedfs-volume\"}"]}]`,
	}

	// Act
	cfg := renderPrometheusConfig(t, sets...)

	// Assert
	sc, ok := federationJob(cfg, "federate-storage")
	if !ok {
		t.Fatal("no federate-storage job rendered")
	}
	if sc.MetricsPath != "/federate" {
		t.Errorf("metrics_path = %q, want /federate", sc.MetricsPath)
	}
	if sc.Scheme != "https" {
		t.Errorf("scheme = %q, want https", sc.Scheme)
	}
	if !sc.HonorLabels {
		t.Error("honor_labels is false: the federated series would be relabelled with this cluster's instance and job")
	}
	if got := sc.Params["match[]"]; len(got) != 1 || got[0] != `{job="seaweedfs-volume"}` {
		t.Errorf("params match[] = %v", got)
	}
	if len(sc.StaticConfigs) != 1 || sc.StaticConfigs[0].Targets[0] != "prometheus.storage.example:443" {
		t.Errorf("static_configs = %+v", sc.StaticConfigs)
	}
}
