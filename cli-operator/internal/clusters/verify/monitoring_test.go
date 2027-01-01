package verify_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
	"github.com/lon9/minerva/cli-operator/internal/clusters/verify"
)

const monitoringCheck = "monitoring"

// alertmanager plays the cluster's Alertmanager: Prometheus keeps Watchdog in
// it, and posting an alert makes it send to the receiver.
type alertmanager struct {
	// noWatchdog is a Prometheus that does not reach the Alertmanager.
	noWatchdog bool
	// What one posted alert adds to the counters of the receiver's integration.
	requests, failedRequests, failedNotifications int
	// silent never sends the posted alert.
	silent bool
	err    map[string]error

	sent, failed, gaveUp int
	alerts               []map[string]any
	silences             []map[string]any
	calls                []string
}

func working() *alertmanager { return &alertmanager{requests: 1} }

func (a *alertmanager) call(_ context.Context, method, path string, params url.Values, body []byte) ([]byte, error) {
	call := method + " " + path
	a.calls = append(a.calls, call)
	if err := a.err[call]; err != nil {
		return nil, err
	}
	switch call {
	case "GET api/v2/alerts":
		if a.noWatchdog || params.Get("filter") != `alertname="Watchdog"` {
			return []byte(`[]`), nil
		}
		return []byte(`[{"labels":{"alertname":"Watchdog"}}]`), nil
	case "GET metrics":
		return []byte(fmt.Sprintf(`# TYPE alertmanager_notification_requests_total counter
alertmanager_notification_requests_total{integration="discord"} %d
alertmanager_notification_requests_total{integration="slack"} 0
alertmanager_notification_requests_total{integration="webhook"} %d
# TYPE alertmanager_notification_requests_failed_total counter
alertmanager_notification_requests_failed_total{integration="discord"} %d
# TYPE alertmanager_notifications_failed_total counter
alertmanager_notifications_failed_total{integration="discord",reason="other"} %d
`, 100+a.sent, 7+len(a.calls), 40+a.failed, 3+a.gaveUp)), nil
	case "POST api/v2/alerts":
		var alerts []map[string]any
		if err := json.Unmarshal(body, &alerts); err != nil {
			return nil, err
		}
		a.alerts = append(a.alerts, alerts...)
		if !a.silent {
			a.sent += a.requests
			a.failed += a.failedRequests
			a.gaveUp += a.failedNotifications
		}
		return nil, nil
	case "POST api/v2/silences":
		var silence map[string]any
		if err := json.Unmarshal(body, &silence); err != nil {
			return nil, err
		}
		a.silences = append(a.silences, silence)
		return []byte(`{"silenceID":"s1"}`), nil
	}
	return nil, fmt.Errorf("unexpected call %s", call)
}

func (a *alertmanager) run(opts verify.Options) preflight.Check {
	d := deps(healthy(), w3Joined)
	cluster := joined()
	d.Target = func() (verify.Target, error) {
		target, err := cluster.target()
		target.Alertmanager = a.call
		return target, err
	}
	for _, c := range verify.Run(context.Background(), w3, opts, d).Checks {
		if c.Name == monitoringCheck {
			return c
		}
	}
	return preflight.Check{}
}

func labels(object map[string]any) map[string]any {
	l, _ := object["labels"].(map[string]any)
	return l
}

// One alert, delivered, is what a run sends: the silence keeps its resolved
// notification from being a second message.
func TestMonitoring_SendsOneAlertAndSeesItDelivered(t *testing.T) {
	a := working()

	check := a.run(quick)

	if check.Status != preflight.StatusPass {
		t.Fatalf("%s = %+v", monitoringCheck, check)
	}
	if len(a.alerts) != 1 {
		t.Fatalf("alerts = %+v", a.alerts)
	}
	posted := labels(a.alerts[0])
	if posted["alertname"] != "MinervaClusterVerify" || posted["cluster"] != "w3" || posted["severity"] != "info" {
		t.Errorf("labels = %+v", posted)
	}
	// A job of its own makes a group of its own, which is sent after group_wait
	// rather than the group_interval of an earlier run's group.
	job, _ := posted["job"].(string)
	if !strings.HasPrefix(job, "clusters-verify-") {
		t.Errorf("job = %q", job)
	}
	ends, err := time.Parse(time.RFC3339, fmt.Sprint(a.alerts[0]["endsAt"]))
	if err != nil || !ends.After(time.Now()) {
		t.Errorf("endsAt = %v, %v", a.alerts[0]["endsAt"], err)
	}
	if len(a.silences) != 1 {
		t.Fatalf("silences = %+v", a.silences)
	}
	matchers := fmt.Sprint(a.silences[0]["matchers"])
	if !strings.Contains(matchers, "name:job") || !strings.Contains(matchers, job) {
		t.Errorf("matchers = %s", matchers)
	}
	silenceEnds, err := time.Parse(time.RFC3339, fmt.Sprint(a.silences[0]["endsAt"]))
	if err != nil || silenceEnds.Before(ends) {
		t.Errorf("the silence ends at %v, before the alert at %v (%v)", silenceEnds, ends, err)
	}
}

func TestMonitoring_Fails(t *testing.T) {
	for name, tc := range map[string]struct {
		alertmanager *alertmanager
		want         string
		posted       bool
	}{
		"Prometheus does not reach the Alertmanager": {&alertmanager{noWatchdog: true, requests: 1}, "Watchdog", false},
		"nothing is sent":            {&alertmanager{silent: true}, "no notification", true},
		"the receiver refuses":       {&alertmanager{requests: 1, failedRequests: 1}, "failed", true},
		"a notification is given up": {&alertmanager{requests: 2, failedNotifications: 1}, "failed", true},
		"the Alertmanager is not reached": {&alertmanager{requests: 1,
			err: map[string]error{"GET api/v2/alerts": errors.New("services \"alertmanager\" not found")}}, "not found", false},
		"the alert cannot be silenced": {&alertmanager{requests: 1,
			err: map[string]error{"POST api/v2/silences": errors.New("forbidden")}}, "forbidden", true},
	} {
		t.Run(name, func(t *testing.T) {
			check := tc.alertmanager.run(quick)

			if check.Status != preflight.StatusFail || !strings.Contains(check.Detail, tc.want) {
				t.Errorf("%s = %+v, want %q", monitoringCheck, check, tc.want)
			}
			if got := len(tc.alertmanager.alerts) == 1; got != tc.posted {
				t.Errorf("alerts = %+v, want posted = %t", tc.alertmanager.alerts, tc.posted)
			}
			// A failed delivery is silenced too: it would arrive after the verdict.
			if tc.posted && tc.alertmanager.err == nil && len(tc.alertmanager.silences) != 1 {
				t.Errorf("silences = %+v", tc.alertmanager.silences)
			}
		})
	}
}

func TestMonitoring_SendsNothingToAClusterThatIsNotTheRegisteredOne(t *testing.T) {
	a := working()
	d := deps(healthy(), w3Joined)
	d.Target = func() (verify.Target, error) {
		target, err := joined().target()
		target.Issuer = func(context.Context) (string, error) { return "https://another.example", nil }
		target.Alertmanager = a.call
		return target, err
	}

	check := status(t, verify.Run(context.Background(), w3, quick, d).Checks, monitoringCheck)

	if check.Status != preflight.StatusFail || len(a.calls) != 0 {
		t.Errorf("%s = %+v, calls = %v", monitoringCheck, check, a.calls)
	}
}

// The Alertmanager is reached through the apiserver's service proxy, so verify
// needs no route into the cluster of its own.
func TestAlertmanagerProxy(t *testing.T) {
	type seen struct{ method, path, query, body, contentType string }
	var requests []seen
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests = append(requests, seen{r.Method, r.URL.Path, r.URL.Query().Get("filter"), string(body), r.Header.Get("Content-Type")})
		_, _ = w.Write([]byte("answer"))
	}))
	t.Cleanup(server.Close)
	kube, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	call := verify.AlertmanagerProxy(kube)

	got, err := call(context.Background(), http.MethodGet, "api/v2/alerts", url.Values{"filter": {`alertname="Watchdog"`}}, nil)
	if err != nil || string(got) != "answer" {
		t.Fatalf("GET = %q, %v", got, err)
	}
	if _, err := call(context.Background(), http.MethodPost, "api/v2/silences", nil, []byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}

	const prefix = "/api/v1/namespaces/monitoring/services/http:alertmanager:9093/proxy/"
	want := []seen{
		{http.MethodGet, prefix + "api/v2/alerts", `alertname="Watchdog"`, "", ""},
		{http.MethodPost, prefix + "api/v2/silences", "", `{"a":1}`, "application/json"},
	}
	for i := range want {
		got := requests[i]
		if want[i].contentType == "" {
			got.contentType = ""
		}
		if got != want[i] {
			t.Errorf("request %d = %+v, want %+v", i, got, want[i])
		}
	}
}
