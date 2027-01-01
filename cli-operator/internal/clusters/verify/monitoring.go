package verify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
	"k8s.io/client-go/kubernetes"

	"github.com/lon9/minerva/cli-operator/internal/clusters/preflight"
)

const (
	// The prometheus chart's Alertmanager.
	alertmanagerNamespace = "monitoring"
	alertmanagerService   = "http:alertmanager:9093"
	// verifyAlertName names the one alert a run sends.
	verifyAlertName = "MinervaClusterVerify"
	// alertLifetimeMargin keeps the alert firing past the wait for it.
	alertLifetimeMargin = 5 * time.Minute
	// silenceMargin keeps the silence past the alert, which would otherwise be
	// told as resolved.
	silenceMargin = time.Hour
	// alertmanagerTimeout bounds one request.
	alertmanagerTimeout = 15 * time.Second
)

// The integrations of the chart's receivers that reach a person. The webhook
// one is the bridge into the notification service.
var receiverIntegrations = map[string]bool{"discord": true, "slack": true}

// AlertmanagerAPI sends one request to the cluster's Alertmanager.
type AlertmanagerAPI func(ctx context.Context, method, path string, params url.Values, body []byte) ([]byte, error)

// AlertmanagerProxy reaches the cluster's Alertmanager through the apiserver's
// service proxy, which needs get and create on services/proxy in monitoring.
func AlertmanagerProxy(kube kubernetes.Interface) AlertmanagerAPI {
	return func(ctx context.Context, method, path string, params url.Values, body []byte) ([]byte, error) {
		bounded, cancel := context.WithTimeout(ctx, alertmanagerTimeout)
		defer cancel()
		request := kube.CoreV1().RESTClient().Verb(method).Namespace(alertmanagerNamespace).
			Resource("services").Name(alertmanagerService).SubResource("proxy").Suffix(path)
		for name, values := range params {
			for _, value := range values {
				request = request.Param(name, value)
			}
		}
		if body != nil {
			request = request.SetHeader("Content-Type", "application/json").Body(body)
		}
		raw, err := request.DoRaw(bounded)
		if err != nil {
			// The body of a refusal says why; the error alone often does not.
			return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(string(raw)))
		}
		return raw, nil
	}
}

// checkMonitoring sends one test alert to the cluster's Alertmanager and sees
// it leave for the receiver, after seeing that Prometheus reaches that
// Alertmanager. It needs no Pod. A pass says that the receiver accepted a
// notification, not that anyone saw it. target is nil unless
// composition.cluster passed.
func checkMonitoring(ctx context.Context, clusterID string, target *Target, opts Options, run testRun) preflight.Check {
	check := preflight.Check{Name: "monitoring", Status: preflight.StatusFail}
	if target == nil {
		check.Detail = "not checked: composition.cluster failed"
		return check
	}
	if err := deliverTestAlert(ctx, clusterID, target.Alertmanager, opts, run); err != nil {
		check.Detail = strings.ReplaceAll(err.Error(), "\n", "; ")
		return check
	}
	check.Status = preflight.StatusPass
	check.Detail = fmt.Sprintf("Prometheus reaches the Alertmanager, and the receiver accepted a notification after the test "+
		"alert %s was sent, which is now silenced; check that the message arrived. The counters do not say which "+
		"alert a notification carried (the heartbeat goes to the same receiver)", verifyAlertName)
	return check
}

func deliverTestAlert(ctx context.Context, clusterID string, api AlertmanagerAPI, opts Options,
	run testRun) (err error) {
	waiting, cancel := context.WithTimeout(ctx, opts.Wait)
	defer cancel()
	if err := WaitFor(waiting, opts.Interval, func(ctx context.Context) error {
		return watchdogArrives(ctx, api)
	}); err != nil {
		return err
	}
	before, err := readDeliveries(ctx, api)
	if err != nil {
		return err
	}
	// A job of its own makes a group of its own: an alert that joins the group
	// of an earlier run waits for group_interval.
	job := "clusters-verify-" + run.id[:8]
	ends := time.Now().UTC().Add(opts.Wait + alertLifetimeMargin)
	if err := postAlert(ctx, api, clusterID, job, ends); err != nil {
		return err
	}
	// Silenced after the verdict either way: neither the resolved notification
	// nor a late delivery should follow it.
	defer func() { err = errors.Join(err, silence(context.WithoutCancel(ctx), api, job, ends.Add(silenceMargin))) }()

	delivering, cancelDelivery := context.WithTimeout(ctx, opts.Wait)
	defer cancelDelivery()
	return WaitFor(delivering, opts.Interval, func(ctx context.Context) error {
		now, err := readDeliveries(ctx, api)
		if err != nil {
			return err
		}
		return delivered(before, now)
	})
}

// watchdogArrives sees the alert that always fires, which only Prometheus
// sends.
func watchdogArrives(ctx context.Context, api AlertmanagerAPI) error {
	raw, err := api(ctx, http.MethodGet, "api/v2/alerts", url.Values{"filter": {`alertname="Watchdog"`}}, nil)
	if err != nil {
		return fmt.Errorf("list the alerts of the Alertmanager: %w", err)
	}
	var alerts []json.RawMessage
	if err := json.Unmarshal(raw, &alerts); err != nil {
		return fmt.Errorf("the alerts of the Alertmanager: %w", err)
	}
	if len(alerts) == 0 {
		return errors.New("the Alertmanager has no Watchdog alert: Prometheus does not send it its alerts")
	}
	return nil
}

// deliveries are the receiver's counters. A request counter is raised as soon
// as the request ends; alertmanager_notifications_total is raised before it is
// sent, so it does not say that anything arrived.
type deliveries struct {
	requests, failedRequests, failedNotifications float64
}

func readDeliveries(ctx context.Context, api AlertmanagerAPI) (deliveries, error) {
	raw, err := api(ctx, http.MethodGet, "metrics", nil, nil)
	if err != nil {
		return deliveries{}, fmt.Errorf("read the metrics of the Alertmanager: %w", err)
	}
	parser := expfmt.NewTextParser(model.UTF8Validation)
	families, err := parser.TextToMetricFamilies(bytes.NewReader(raw))
	if err != nil {
		return deliveries{}, fmt.Errorf("parse the metrics of the Alertmanager: %w", err)
	}
	if families["alertmanager_notification_requests_total"] == nil {
		return deliveries{}, errors.New("the Alertmanager exposes no alertmanager_notification_requests_total")
	}
	return deliveries{
		requests:            sumForReceivers(families["alertmanager_notification_requests_total"]),
		failedRequests:      sumForReceivers(families["alertmanager_notification_requests_failed_total"]),
		failedNotifications: sumForReceivers(families["alertmanager_notifications_failed_total"]),
	}, nil
}

func sumForReceivers(family *dto.MetricFamily) float64 {
	var sum float64
	for _, metric := range family.GetMetric() {
		for _, label := range metric.GetLabel() {
			if label.GetName() == "integration" && receiverIntegrations[label.GetValue()] {
				sum += metric.GetCounter().GetValue()
			}
		}
	}
	return sum
}

func delivered(before, now deliveries) error {
	failedRequests := now.failedRequests - before.failedRequests
	failedNotifications := now.failedNotifications - before.failedNotifications
	if failedRequests > 0 || failedNotifications > 0 {
		return fmt.Errorf("%.0f request(s) to the receiver failed and %.0f notification(s) were given up since the test "+
			"alert; see the Alertmanager's log and its webhook Secret", failedRequests, failedNotifications)
	}
	if now.requests-before.requests <= 0 {
		return errors.New("no notification has been sent to a discord or slack receiver since the test alert")
	}
	return nil
}

func postAlert(ctx context.Context, api AlertmanagerAPI, clusterID, job string, ends time.Time) error {
	alerts := []map[string]any{{
		"labels": map[string]string{"alertname": verifyAlertName, "severity": "info", "cluster": clusterID, "job": job},
		"annotations": map[string]string{"summary": fmt.Sprintf(
			"Test alert from minerva-operator clusters verify for the cluster %s. Nothing is wrong.", clusterID)},
		"startsAt": time.Now().UTC().Format(time.RFC3339),
		"endsAt":   ends.Format(time.RFC3339),
	}}
	if err := postJSON(ctx, api, "api/v2/alerts", alerts); err != nil {
		return fmt.Errorf("send the test alert: %w", err)
	}
	return nil
}

func silence(ctx context.Context, api AlertmanagerAPI, job string, ends time.Time) error {
	body := map[string]any{
		"matchers":  []map[string]any{{"name": "job", "value": job, "isRegex": false, "isEqual": true}},
		"startsAt":  time.Now().UTC().Format(time.RFC3339),
		"endsAt":    ends.Format(time.RFC3339),
		"createdBy": "minerva-operator clusters verify",
		"comment":   "keeps the test alert of one run from a second notification",
	}
	if err := postJSON(ctx, api, "api/v2/silences", body); err != nil {
		return fmt.Errorf("silence the test alert, which will also be told as resolved: %w", err)
	}
	return nil
}

func postJSON(ctx context.Context, api AlertmanagerAPI, path string, body any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode the request: %w", err)
	}
	_, err = api(ctx, http.MethodPost, path, nil, raw)
	return err
}
