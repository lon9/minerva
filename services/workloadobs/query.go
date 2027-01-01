// Package workloadobs implements Workload Observability Service
// (docs/design/workload-observability-design.md, ADR-0079, ADR-0099): the tenant
// read API for a workload's runtime logs and fixed metric series.
//
// Isolation is enforced here and only here. Callers never send LogsQL or
// PromQL: this file renders fixed templates into which only validated
// identifiers and quoted literals are placed, so a request can never widen the
// namespace or workload it was authorised for.
package workloadobs

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	workloadobsv1 "github.com/lon9/minerva/proto/paas/workloadobs/v1"
)

// ErrInvalidArgument marks a request the service refuses before it reaches a
// backend. The Connect layer maps it to INVALID_ARGUMENT.
var ErrInvalidArgument = errors.New("workloadobs: invalid argument")

// Field names the log collector must put on every line (Phase 2,
// deploy/log-collector): the Namespace and the paas.dev/workload-* labels of
// the Pod, plus the Pod and container names.
const (
	logFieldNamespace    = "namespace"
	logFieldWorkloadKind = "workload_kind"
	logFieldWorkloadID   = "workload_id"
	logFieldPod          = "pod"
	logFieldContainer    = "container"
	logFieldMessage      = "_msg"
)

// maxContainsBytes bounds the substring filter: it becomes a regex in a GET
// query string, so an unbounded one is a cheap way to burden the apiserver and
// VictoriaLogs.
const maxContainsBytes = 256

// identifier is what an environment id, a workload id, a Pod name and a
// container name must look like: a DNS-1123 label. It excludes every character
// that is special in LogsQL or PromQL, so these values need no escaping.
var identifier = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// logTarget is a validated-on-use description of which log lines to read.
type logTarget struct {
	EnvironmentID string
	WorkloadKind  string
	WorkloadID    string
	Pod           string
	Container     string
	Contains      string
	MinLevel      workloadobsv1.LogLevel
}

func kindName(kind workloadobsv1.WorkloadKind) (string, error) {
	switch kind {
	case workloadobsv1.WorkloadKind_WORKLOAD_KIND_APPLICATION:
		return paasv1beta1.WorkloadKindApplication, nil
	case workloadobsv1.WorkloadKind_WORKLOAD_KIND_FUNCTION:
		return paasv1beta1.WorkloadKindFunction, nil
	case workloadobsv1.WorkloadKind_WORKLOAD_KIND_JOB:
		return paasv1beta1.WorkloadKindJob, nil
	}
	return "", fmt.Errorf("%w: workload_kind must be WORKLOAD_KIND_APPLICATION, WORKLOAD_KIND_FUNCTION or WORKLOAD_KIND_JOB", ErrInvalidArgument)
}

func requireIdentifier(field, value string) error {
	if !identifier.MatchString(value) {
		return fmt.Errorf("%w: %s must be a lowercase DNS label", ErrInvalidArgument, field)
	}
	return nil
}

// validateWorkload checks the identifiers every query is built from.
func validateWorkload(environmentID, kind, workloadID string) error {
	switch kind {
	case paasv1beta1.WorkloadKindApplication, paasv1beta1.WorkloadKindFunction, paasv1beta1.WorkloadKindJob:
	default:
		return fmt.Errorf("%w: unsupported workload_kind", ErrInvalidArgument)
	}
	if err := requireIdentifier("environment_id", environmentID); err != nil {
		return err
	}
	return requireIdentifier("workload_id", workloadID)
}

// logFilter renders the LogsQL filter for t: exact matches on the fields the
// collector sets, and a regex-escaped substring match on the message. Quoting
// goes through strconv.Quote, so a quote, backslash or newline in a literal
// cannot end it.
func logFilter(t logTarget) (string, error) {
	if err := validateWorkload(t.EnvironmentID, t.WorkloadKind, t.WorkloadID); err != nil {
		return "", err
	}
	q := exactMatch(logFieldNamespace, paasv1beta1.NamespaceName(t.EnvironmentID)) +
		" " + exactMatch(logFieldWorkloadKind, t.WorkloadKind) +
		" " + exactMatch(logFieldWorkloadID, t.WorkloadID)
	if t.Pod != "" {
		if err := requireIdentifier("pod", t.Pod); err != nil {
			return "", err
		}
		q += " " + exactMatch(logFieldPod, t.Pod)
	}
	if t.Container != "" {
		if err := requireIdentifier("container", t.Container); err != nil {
			return "", err
		}
		q += " " + exactMatch(logFieldContainer, t.Container)
	}
	if len(t.Contains) > maxContainsBytes {
		return "", fmt.Errorf("%w: contains may be at most %d bytes", ErrInvalidArgument, maxContainsBytes)
	}
	if t.Contains != "" {
		q += " " + logFieldMessage + ":~" + strconv.Quote(regexp.QuoteMeta(t.Contains))
	}
	if t.MinLevel != workloadobsv1.LogLevel_LOG_LEVEL_UNSPECIFIED {
		pattern, err := levelPattern(t.MinLevel)
		if err != nil {
			return "", err
		}
		q += " " + logFieldMessage + ":~" + strconv.Quote(pattern)
	}
	return q, nil
}

func exactMatch(field, value string) string {
	return field + ":=" + strconv.Quote(value)
}

// promQuery renders the fixed PromQL for metric. Only the Namespace and the
// workload id are embedded, both validated identifiers.
//
// Traffic series are Traefik's traefik_service_* series, summed over every
// backend of the application (see trafficServiceMatcher). The traefik_router_*
// series would give one label for the whole application, but they only exist
// when Traefik runs with addRoutersLabels, which no deployment sets, and only
// for a Canary application's TraefikService. Pod series are matched by
// Deployment name: the Deployment is named after the application, and
// Flagger's primary Deployment adds "-primary".
func promQuery(metric workloadobsv1.WorkloadMetric, environmentID, kind, workloadID string) (string, error) {
	if err := validateWorkload(environmentID, kind, workloadID); err != nil {
		return "", err
	}
	if kind == paasv1beta1.WorkloadKindJob {
		// A run is short-lived and has no fixed series (workload-observability-design.md 3章).
		return "", fmt.Errorf("%w: a Job has no metrics; read its logs", ErrInvalidArgument)
	}
	if kind == paasv1beta1.WorkloadKindFunction {
		return functionPromQuery(metric, environmentID, workloadID)
	}
	ns := paasv1beta1.NamespaceName(environmentID)
	service := trafficServiceMatcher(ns, workloadID)
	// container="" selects the Pod-level cAdvisor series (the Pod cgroup, all its containers): some
	// kubelets, kind's among them, export no per-container series at all.
	pods := fmt.Sprintf(`namespace=%q, pod=~"%s(-primary)?-[a-z0-9]+-[a-z0-9]+", container=""`, ns, workloadID)
	requests := fmt.Sprintf(`traefik_service_requests_total{service=~%q`, service)
	buckets := fmt.Sprintf(`traefik_service_request_duration_seconds_bucket{service=~%q}`, service)

	switch metric {
	case workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_REQUEST_RATE:
		return fmt.Sprintf(`sum(rate(%s}[1m]))`, requests), nil
	case workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_ERROR_RATE:
		return fmt.Sprintf(`sum(rate(%s, code=~"5.."}[1m])) / sum(rate(%s}[1m]))`, requests, requests), nil
	case workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_LATENCY_P50:
		return latencyQuantile("0.5", buckets), nil
	case workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_LATENCY_P95:
		return latencyQuantile("0.95", buckets), nil
	case workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_LATENCY_P99:
		return latencyQuantile("0.99", buckets), nil
	case workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_CPU_USAGE:
		return fmt.Sprintf(`sum(rate(container_cpu_usage_seconds_total{%s}[1m]))`, pods), nil
	case workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_MEMORY_USAGE:
		return fmt.Sprintf(`sum(container_memory_working_set_bytes{%s})`, pods), nil
	case workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_READY_REPLICAS:
		return fmt.Sprintf(`sum(kube_deployment_status_replicas_ready{namespace=%q, deployment=~"%s(-primary)?"})`, ns, workloadID), nil
	}
	return "", fmt.Errorf("%w: unsupported metric", ErrInvalidArgument)
}

// trafficServiceMatcher is the regular expression (PromQL anchors it) over the
// service label of every Traefik backend that serves the application:
//   - <ns>-<app>-<20 hex>: the Service the IngressRoute names directly (a
//     RollingUpdate application); the hash is Traefik's, not derivable;
//   - <ns>-<app>-primary-<port> and <ns>-<app>-canary-<port>: the backends of
//     the TraefikService Flagger manages (a Canary application).
//
// Summing them gives the application's traffic whichever strategy it uses. ns
// and appID are validated identifiers, so they need no escaping.
func trafficServiceMatcher(ns, appID string) string {
	return ns + "-" + appID + "-(primary-[0-9]+|canary-[0-9]+|[0-9a-f]{20})@kubernetescrd"
}

func latencyQuantile(quantile, buckets string) string {
	return fmt.Sprintf(`histogram_quantile(%s, sum by (le) (rate(%s[1m])))`, quantile, buckets)
}

// functionPromQuery renders the fixed PromQL of a Function (docs/design/function-design.md
// section 8). Traffic series are the Knative queue-proxy's
// kn_serving_invocation_duration_seconds_*, which carry no Function label of
// their own: the Pod scrape job must relabel paas.dev/workload-id (the
// function id) into workload_id (and keep the namespace label), as the
// knative-queue-proxy job of deploy/helm/prometheus does. A Function scales to zero, so an idle one
// legitimately returns an empty series. Pod series are matched by the
// Revision's Deployment name, <function-id>-<version-id>-deployment.
func functionPromQuery(metric workloadobsv1.WorkloadMetric, environmentID, functionID string) (string, error) {
	ns := paasv1beta1.NamespaceName(environmentID)
	selector := fmt.Sprintf(`namespace=%q, workload_id=%q`, ns, functionID)
	count := fmt.Sprintf(`kn_serving_invocation_duration_seconds_count{%s`, selector)
	buckets := fmt.Sprintf(`kn_serving_invocation_duration_seconds_bucket{%s}`, selector)
	pods := fmt.Sprintf(`namespace=%q, pod=~"%s-fnv-[a-z0-9]+-deployment-[a-z0-9]+-[a-z0-9]+", container=""`, ns, functionID)

	switch metric {
	case workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_REQUEST_RATE:
		return fmt.Sprintf(`sum(rate(%s}[1m]))`, count), nil
	case workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_ERROR_RATE:
		return fmt.Sprintf(`sum(rate(%s, http_response_status_code=~"5.."}[1m])) / sum(rate(%s}[1m]))`, count, count), nil
	case workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_LATENCY_P50:
		return latencyQuantile("0.5", buckets), nil
	case workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_LATENCY_P95:
		return latencyQuantile("0.95", buckets), nil
	case workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_LATENCY_P99:
		return latencyQuantile("0.99", buckets), nil
	case workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_CPU_USAGE:
		return fmt.Sprintf(`sum(rate(container_cpu_usage_seconds_total{%s}[1m]))`, pods), nil
	case workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_MEMORY_USAGE:
		return fmt.Sprintf(`sum(container_memory_working_set_bytes{%s})`, pods), nil
	case workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_READY_REPLICAS:
		return fmt.Sprintf(`sum(kube_deployment_status_replicas_ready{namespace=%q, deployment=~"%s-fnv-[a-z0-9]+-deployment"})`, ns, functionID), nil
	}
	return "", fmt.Errorf("%w: unsupported metric", ErrInvalidArgument)
}
