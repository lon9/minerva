package prometheuschart

import (
	"strings"
	"testing"
)

const externalHeartbeat = "heartbeat-external"

func TestAlertmanagerChart_ExternalHeartbeatIsOffByDefault(t *testing.T) {
	cfg := renderAlertmanagerConfig(t)

	for _, r := range cfg.Receivers {
		if r.Name == externalHeartbeat || (r.Name == "heartbeat" && len(r.WebhookConfigs) != 0) {
			t.Errorf("receiver %+v rendered without heartbeat.externalSecret", r)
		}
	}
}

func TestAlertmanagerChart_ExternalHeartbeatPingsAMonitorOutsideTheCluster(t *testing.T) {
	args := []string{"--set", "alertmanager.heartbeat.externalSecret.name=dead-mans-switch"}
	cfg := renderAlertmanagerConfig(t, args...)

	hb := findReceiver(t, cfg, externalHeartbeat)
	if len(hb.WebhookConfigs) != 1 || hb.WebhookConfigs[0].URLFile != "/etc/alertmanager/heartbeat/ping-url" || hb.WebhookConfigs[0].URL != "" {
		t.Fatalf("webhook_configs = %+v, want the URL read from the Secret's file", hb.WebhookConfigs)
	}
	// Prometheus going away resolves the Watchdog; a ping for that would count as a sign of life.
	if hb.WebhookConfigs[0].SendResolved {
		t.Error("the monitor is pinged when the Watchdog resolves")
	}
	if got := findReceiver(t, cfg, "direct").WebhookConfigs; len(got) != 0 {
		t.Errorf("only the heartbeat may reach the monitor, direct has %v", got)
	}
	deployment := string(renderNamed(t, "Deployment", "alertmanager", args...))
	for _, want := range []string{"secretName: dead-mans-switch", "mountPath: /etc/alertmanager/heartbeat"} {
		if !strings.Contains(deployment, want) {
			t.Errorf("Deployment lacks %q", want)
		}
	}
}

// The monitor needs pings minutes apart to notice quickly; a chat must not get one that often.
func TestAlertmanagerChart_ExternalHeartbeatHasItsOwnIntervalAndLeavesTheChatIts(t *testing.T) {
	cfg := renderAlertmanagerConfig(t,
		"--set", "alertmanager.heartbeat.externalSecret.name=dead-mans-switch",
		"--set", "alertmanager.heartbeat.externalSecret.interval=2m",
		"--set", "alertmanager.heartbeat.interval=30m")

	var watchdog []alertmanagerRoute
	for _, r := range cfg.Route.Routes {
		if len(r.Matchers) == 1 && r.Matchers[0] == `alertname="Watchdog"` {
			watchdog = append(watchdog, r)
		}
	}
	if len(watchdog) != 2 || watchdog[0].Receiver != externalHeartbeat || watchdog[1].Receiver != "heartbeat" {
		t.Fatalf("Watchdog routes = %+v, want the monitor's, then the chat's", watchdog)
	}
	if !watchdog[0].Continue {
		t.Error("the monitor's route ends the matching, so the chat gets no heartbeat")
	}
	requireSentEvery(t, watchdog[0], "2m")
	requireSentEvery(t, watchdog[1], "30m")
}
