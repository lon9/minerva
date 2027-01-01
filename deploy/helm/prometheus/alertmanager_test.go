package prometheuschart

import (
	"bytes"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// OPS-04 (CF-39): the rules existed but nothing carried a firing alert to a person. These tests
// pin the Alertmanager that ships in this chart and the direct receiver it sends to. The
// receiver is the path that does not depend on the notification service (ADR-0135 Decision 10):
// the notification service, Postgres or this Prometheus being down must still reach someone.

type alertmanagerRoute struct {
	Receiver       string              `yaml:"receiver"`
	GroupInterval  string              `yaml:"group_interval"`
	GroupBy        []string            `yaml:"group_by"`
	RepeatInterval string              `yaml:"repeat_interval"`
	Continue       bool                `yaml:"continue"`
	Matchers       []string            `yaml:"matchers"`
	Routes         []alertmanagerRoute `yaml:"routes"`
}

type alertmanagerReceiver struct {
	Name           string `yaml:"name"`
	DiscordConfigs []struct {
		WebhookURL     string `yaml:"webhook_url"`
		WebhookURLFile string `yaml:"webhook_url_file"`
		Title          string `yaml:"title"`
	} `yaml:"discord_configs"`
	WebhookConfigs []struct {
		URL          string `yaml:"url"`
		URLFile      string `yaml:"url_file"`
		SendResolved bool   `yaml:"send_resolved"`
		HTTPConfig   struct {
			Authorization struct {
				CredentialsFile string `yaml:"credentials_file"`
			} `yaml:"authorization"`
		} `yaml:"http_config"`
	} `yaml:"webhook_configs"`
	SlackConfigs []struct {
		APIURL     string `yaml:"api_url"`
		APIURLFile string `yaml:"api_url_file"`
		Title      string `yaml:"title"`
	} `yaml:"slack_configs"`
}

type alertmanagerConfig struct {
	Route     alertmanagerRoute      `yaml:"route"`
	Receivers []alertmanagerReceiver `yaml:"receivers"`
}

type namedDoc struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Data map[string]string `yaml:"data"`
}

// renderNamed returns the one manifest of the given kind and name from the chart rendered with
// the base receiver values plus extra.
func renderNamed(t *testing.T, kind, name string, extra ...string) []byte {
	t.Helper()
	return renderNamedRaw(t, kind, name, append(append([]string{}, baseSetArgs...), extra...)...)
}

func renderNamedRaw(t *testing.T, kind, name string, setArgs ...string) []byte {
	t.Helper()
	for _, doc := range bytes.Split([]byte(renderTemplateRaw(t, setArgs...)), []byte("\n---\n")) {
		var probe namedDoc
		if err := yaml.Unmarshal(doc, &probe); err == nil && probe.Kind == kind && probe.Metadata.Name == name {
			return doc
		}
	}
	t.Fatalf("no %s %q rendered", kind, name)
	return nil
}

func renderAlertmanagerConfig(t *testing.T, extra ...string) alertmanagerConfig {
	t.Helper()
	var cm namedDoc
	if err := yaml.Unmarshal(renderNamed(t, "ConfigMap", "alertmanager-config", extra...), &cm); err != nil {
		t.Fatal(err)
	}
	var cfg alertmanagerConfig
	if err := yaml.Unmarshal([]byte(cm.Data["alertmanager.yml"]), &cfg); err != nil {
		t.Fatalf("unmarshal alertmanager.yml: %v\n%s", err, cm.Data["alertmanager.yml"])
	}
	return cfg
}

func renderAlertmanagerDeployment(t *testing.T, extra ...string) deployment {
	t.Helper()
	var d deployment
	if err := yaml.Unmarshal(renderNamed(t, "Deployment", "alertmanager", extra...), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func findReceiver(t *testing.T, cfg alertmanagerConfig, name string) alertmanagerReceiver {
	t.Helper()
	for _, r := range cfg.Receivers {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("no receiver %q in %+v", name, cfg.Receivers)
	return alertmanagerReceiver{}
}

func findRoute(t *testing.T, cfg alertmanagerConfig, matcher string) alertmanagerRoute {
	t.Helper()
	for _, r := range cfg.Route.Routes {
		for _, m := range r.Matchers {
			if m == matcher {
				return r
			}
		}
	}
	t.Fatalf("no route with matcher %q in %+v", matcher, cfg.Route.Routes)
	return alertmanagerRoute{}
}

// requireSentEvery checks that a route sends on every flush. Alertmanager flushes a group each
// group_interval and drops what it sent less than repeat_interval ago: with the two equal, every
// other flush is dropped and the interval doubles (measured with v0.28.1 and v0.35.1).
func requireSentEvery(t *testing.T, route alertmanagerRoute, interval string) {
	t.Helper()
	if route.GroupInterval != interval {
		t.Errorf("%s: group_interval = %q, want %s", route.Receiver, route.GroupInterval, interval)
	}
	group, err := time.ParseDuration(route.GroupInterval)
	if err != nil {
		t.Fatal(err)
	}
	repeat, err := time.ParseDuration(route.RepeatInterval)
	if err != nil {
		t.Fatal(err)
	}
	if repeat <= 0 || repeat >= group {
		t.Errorf("%s: repeat_interval = %s, want below group_interval %s", route.Receiver, repeat, group)
	}
}

type prometheusConfigWithAlerting struct {
	Alerting *struct {
		Alertmanagers []struct {
			StaticConfigs []struct {
				Targets []string `yaml:"targets"`
			} `yaml:"static_configs"`
		} `yaml:"alertmanagers"`
	} `yaml:"alerting"`
	ScrapeConfigs []scrapeConfig `yaml:"scrape_configs"`
}

func renderPrometheusAlerting(t *testing.T, setArgs ...string) prometheusConfigWithAlerting {
	t.Helper()
	var cm namedDoc
	if err := yaml.Unmarshal(renderNamedRaw(t, "ConfigMap", "prometheus-config", setArgs...), &cm); err != nil {
		t.Fatal(err)
	}
	var cfg prometheusConfigWithAlerting
	if err := yaml.Unmarshal([]byte(cm.Data["prometheus.yml"]), &cfg); err != nil {
		t.Fatalf("unmarshal prometheus.yml: %v", err)
	}
	return cfg
}

func TestAlertmanagerChart_RefusesToRenderWithoutAReceiver(t *testing.T) {
	for name, args := range map[string][]string{
		"no type":   {"--set", "alertmanager.receiver.webhookSecret.name=s"},
		"no secret": {"--set", "alertmanager.receiver.type=discord"},
		"bad type":  {"--set", "alertmanager.receiver.type=pagerduty", "--set", "alertmanager.receiver.webhookSecret.name=s"},
	} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command("helm", append([]string{"template", "prometheus", "."}, args...)...)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Run(); err == nil {
				t.Fatal("helm template succeeded; an Alertmanager with no receiver is what left alerts unseen")
			}
			if !strings.Contains(stderr.String(), "alertmanager.receiver") {
				t.Errorf("error does not name the missing value: %s", stderr.String())
			}
		})
	}
}

func TestAlertmanagerChart_CanBeDisabledWithoutAReceiver(t *testing.T) {
	out := renderTemplateRaw(t, "--set", "alertmanager.enabled=false")
	if strings.Contains(out, "name: alertmanager") {
		t.Error("alertmanager.enabled=false still renders alertmanager objects")
	}
	if cfg := renderPrometheusAlerting(t, "--set", "alertmanager.enabled=false"); cfg.Alerting != nil {
		t.Errorf("alerting block rendered with Alertmanager disabled: %+v", cfg.Alerting)
	}
}

func TestAlertmanagerChart_PrometheusSendsAlertsToItAndScrapesIt(t *testing.T) {
	cfg := renderPrometheusAlerting(t, baseSetArgs...)
	if cfg.Alerting == nil || len(cfg.Alerting.Alertmanagers) != 1 {
		t.Fatalf("prometheus.yml alerting = %+v, want one alertmanagers entry", cfg.Alerting)
	}
	got := cfg.Alerting.Alertmanagers[0].StaticConfigs[0].Targets
	if len(got) != 1 || got[0] != "alertmanager:9093" {
		t.Errorf("alertmanager targets = %v, want [alertmanager:9093]", got)
	}
	// Alertmanager's own metrics feed AlertmanagerNotificationsFailing.
	for _, sc := range cfg.ScrapeConfigs {
		if sc.JobName == "alertmanager" {
			return
		}
	}
	t.Error("no alertmanager scrape job: a receiver that rejects every notification would go unseen")
}

func TestAlertmanagerChart_DirectReceiverReadsTheWebhookFromASecretFile(t *testing.T) {
	out := renderTemplate(t, "--set", "alertmanager.receiver.webhookSecret.name=my-hook")
	if strings.Contains(out, "discord.com/api/webhooks") || strings.Contains(out, "hooks.slack.com") {
		t.Error("a webhook URL appears in the rendered chart")
	}
	cfg := renderAlertmanagerConfig(t)
	r := findReceiver(t, cfg, "direct")
	if len(r.DiscordConfigs) != 1 || r.DiscordConfigs[0].WebhookURLFile == "" || r.DiscordConfigs[0].WebhookURL != "" {
		t.Errorf("direct receiver must use webhook_url_file only: %+v", r.DiscordConfigs)
	}
	d := renderAlertmanagerDeployment(t, "--set", "alertmanager.receiver.webhookSecret.name=my-hook")
	var mounted bool
	for _, v := range d.Spec.Template.Spec.Volumes {
		if v.Name == "webhook" {
			mounted = true
		}
	}
	if !mounted {
		t.Error("the Deployment does not mount the webhook Secret")
	}
	if !strings.Contains(out, "secretName: my-hook") {
		t.Error("webhook volume does not use alertmanager.receiver.webhookSecret.name")
	}
}

func TestAlertmanagerChart_SlackReceiverUsesApiUrlFile(t *testing.T) {
	cfg := renderAlertmanagerConfig(t, "--set", "alertmanager.receiver.type=slack")
	r := findReceiver(t, cfg, "direct")
	if len(r.SlackConfigs) != 1 || r.SlackConfigs[0].APIURLFile == "" || r.SlackConfigs[0].APIURL != "" {
		t.Errorf("slack receiver must use api_url_file only: %+v", r.SlackConfigs)
	}
	if len(r.DiscordConfigs) != 0 {
		t.Error("slack type also rendered a discord config")
	}
}

func TestAlertmanagerChart_DeadMansSwitchReachesTheSameDestinationOnItsOwnInterval(t *testing.T) {
	cfg := renderAlertmanagerConfig(t, "--set", "alertmanager.heartbeat.interval=30m")
	route := findRoute(t, cfg, `alertname="Watchdog"`)
	requireSentEvery(t, route, "30m")
	hb := findReceiver(t, cfg, route.Receiver)
	if len(hb.DiscordConfigs) != 1 || hb.DiscordConfigs[0].WebhookURLFile == "" {
		t.Fatalf("heartbeat receiver %q has no discord config reading the webhook file: %+v", route.Receiver, hb)
	}
	direct := findReceiver(t, cfg, "direct")
	if hb.DiscordConfigs[0].WebhookURLFile != direct.DiscordConfigs[0].WebhookURLFile {
		t.Error("heartbeat goes to a different webhook than the alerts")
	}
	if !strings.Contains(strings.ToLower(hb.DiscordConfigs[0].Title), "heartbeat") {
		t.Errorf("heartbeat title %q does not say it is a heartbeat, so it reads as an incident", hb.DiscordConfigs[0].Title)
	}
}

// MeteringCollectionGap fires on every snapshot-type meter until IMP-27 / REL-011 is fixed, so
// routing it to a person now would train them to ignore the channel. It stays visible on the
// Prometheus Alerts page; this test pins that it is a decision, not an accident, and fails when
// the route is deleted so the TODO is not forgotten.
func TestAlertmanagerChart_MeteringCollectionGapIsHeldBackUntilItsSourceIsFixed(t *testing.T) {
	cfg := renderAlertmanagerConfig(t)
	route := findRoute(t, cfg, `alertname="MeteringCollectionGap"`)
	held := findReceiver(t, cfg, route.Receiver)
	if len(held.DiscordConfigs)+len(held.SlackConfigs) != 0 {
		t.Errorf("MeteringCollectionGap route %q still sends somewhere", route.Receiver)
	}
}

// One stopped node takes a target of nearly every job down with it: grouped by job, that is one
// message for each of them.
func TestAlertmanagerChart_TargetsThatWentDownTogetherAreOneMessage(t *testing.T) {
	// Arrange / Act
	route := findRoute(t, renderAlertmanagerConfig(t), `alertname="ScrapeTargetDown"`)

	// Assert
	if route.Receiver != "direct" {
		t.Errorf("receiver = %q, want direct", route.Receiver)
	}
	if !slices.Equal(route.GroupBy, []string{"alertname"}) {
		t.Errorf("group_by = %v, want only alertname", route.GroupBy)
	}
}

func TestAlertmanagerChart_RunsAsNonRootWithoutPrivilegeEscalationAndBounded(t *testing.T) {
	d := renderAlertmanagerDeployment(t)
	if d.Spec.Replicas != 1 {
		t.Errorf("replicas = %d, want 1 (one instance keeps silences and the notification log coherent)", d.Spec.Replicas)
	}
	sc := d.Spec.Template.Spec.SecurityContext
	if sc.RunAsNonRoot == nil || !*sc.RunAsNonRoot || sc.RunAsUser == nil || *sc.RunAsUser == 0 {
		t.Errorf("pod securityContext = %+v, want a numeric non-root user", sc)
	}
	c := d.Spec.Template.Spec.Containers[0]
	if c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation {
		t.Error("allowPrivilegeEscalation is not false")
	}
	if c.Resources.Requests.CPU == "" || c.Resources.Limits.Memory == "" {
		t.Errorf("resources = %+v, want requests and limits (every container declares both)", c.Resources)
	}
	if !strings.Contains(c.Image, "prom/alertmanager:v") {
		t.Errorf("image = %q, want a pinned prom/alertmanager tag", c.Image)
	}
}

func TestAlertmanagerChart_ConfigChangeRollsThePod(t *testing.T) {
	checksum := func(interval string) string {
		out := renderNamed(t, "Deployment", "alertmanager", "--set", "alertmanager.heartbeat.interval="+interval)
		for _, l := range strings.Split(string(out), "\n") {
			if strings.Contains(l, "checksum/config") {
				return strings.TrimSpace(l)
			}
		}
		t.Fatal("no checksum/config annotation on the alertmanager Deployment")
		return ""
	}
	if checksum("10m") == checksum("20m") {
		t.Error("changing the heartbeat interval does not change checksum/config; Alertmanager would keep the old config")
	}
}

func TestAlertmanagerChart_LoadsTheAlertmanagerRules(t *testing.T) {
	out := renderTemplate(t)
	for _, want := range []string{
		"alertmanager-alerts.yml: |",
		"alert: Watchdog",
		"alert: AlertmanagerNotificationsFailing",
		"alert: PrometheusNotConnectedToAlertmanagers",
		"mountPath: /etc/prometheus/rules/alertmanager-alerts.yml",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered chart is missing %q", want)
		}
	}
}

func TestAlertmanagerChart_LoadsThePlatformHealthRules(t *testing.T) {
	out := renderTemplate(t)
	for _, want := range []string{
		"platform-health-alerts.yml: |",
		"alert: PlatformServer5xxRate",
		"alert: IamServerErrors",
		"alert: AuditEventsNotDraining",
		"alert: NotificationEventsNotDraining",
		"alert: EventbusConsumerStalled",
		"alert: PlatformPostgresBackupMissing",
		"alert: PlatformPostgresPoolerWaiting",
		"mountPath: /etc/prometheus/rules/platform-health-alerts.yml",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered chart is missing %q", want)
		}
	}
}

// OPS-04 / ADR-0135 Decision 10: the bridge is a second path on the direct receiver, off by
// default, and never replaces the direct Discord/Slack send.
func directReceiver(t *testing.T, cfg alertmanagerConfig) alertmanagerReceiver {
	t.Helper()
	for _, r := range cfg.Receivers {
		if r.Name == "direct" {
			return r
		}
	}
	t.Fatal("no direct receiver")
	return alertmanagerReceiver{}
}

func TestAlertmanagerBridge_isOffByDefault(t *testing.T) {
	if got := directReceiver(t, renderAlertmanagerConfig(t)).WebhookConfigs; len(got) != 0 {
		t.Fatalf("webhook_configs = %v, want none without alertmanager.bridge.enabled", got)
	}
}

func TestAlertmanagerBridge_addsAWebhookToTheDirectReceiverOnly(t *testing.T) {
	cfg := renderAlertmanagerConfig(t,
		"--set", "alertmanager.bridge.enabled=true",
		"--set", "alertmanager.bridge.url=http://alertmanager-bridge.monitoring.svc:8095/alerts",
		"--set", "alertmanager.bridge.tokenSecret.name=alertmanager-bridge-token")

	direct := directReceiver(t, cfg)
	if len(direct.WebhookConfigs) != 1 {
		t.Fatalf("direct webhook_configs = %d, want 1", len(direct.WebhookConfigs))
	}
	w := direct.WebhookConfigs[0]
	if w.URL != "http://alertmanager-bridge.monitoring.svc:8095/alerts" || !w.SendResolved {
		t.Errorf("webhook = %+v", w)
	}
	if !strings.HasPrefix(w.HTTPConfig.Authorization.CredentialsFile, "/etc/alertmanager/bridge/") {
		t.Errorf("token must come from a mounted file, got %q", w.HTTPConfig.Authorization.CredentialsFile)
	}
	if len(direct.DiscordConfigs)+len(direct.SlackConfigs) != 1 {
		t.Error("the direct Discord/Slack send must stay alongside the bridge")
	}
	for _, r := range cfg.Receivers {
		if r.Name != "direct" && len(r.WebhookConfigs) != 0 {
			t.Errorf("receiver %q must not reach the bridge (heartbeat and held stay off it)", r.Name)
		}
	}
}

func TestAlertmanagerBridge_requiresURLAndTokenSecretWhenEnabled(t *testing.T) {
	for name, set := range map[string][]string{
		"no url":    {"--set", "alertmanager.bridge.enabled=true", "--set", "alertmanager.bridge.tokenSecret.name=x"},
		"no secret": {"--set", "alertmanager.bridge.enabled=true", "--set", "alertmanager.bridge.url=http://b/alerts"},
	} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command("helm", append([]string{"template", "."}, append(append([]string{}, baseSetArgs...), set...)...)...)
			if out, err := cmd.CombinedOutput(); err == nil {
				t.Fatalf("render succeeded, want a required-value failure:\n%s", out)
			}
		})
	}
}
