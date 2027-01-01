package workloadobs

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"uuid"

	"github.com/stretchr/testify/require"

	workloadobsv1 "github.com/lon9/minerva/proto/paas/workloadobs/v1"
)

const (
	testEnvID = "0198f1a2-7b3c-7d4e-8f50-123456789abc"
	testAppID = "0198f1a2-7b3c-7d4e-8f50-aaaaaaaaaaaa"
)

func TestLogFilter_pinsNamespaceAndWorkloadLabels(t *testing.T) {
	// Act
	q, err := logFilter(logTarget{EnvironmentID: testEnvID, WorkloadKind: "application", WorkloadID: testAppID})

	// Assert
	require.NoError(t, err)
	require.Equal(t, `namespace:="env-`+testEnvID+`" workload_kind:="application" workload_id:="`+testAppID+`"`, q)
}

func TestLogFilter_addsPodContainerAndContainsOnlyWhenGiven(t *testing.T) {
	// Act
	q, err := logFilter(logTarget{EnvironmentID: testEnvID, WorkloadKind: "application", WorkloadID: testAppID, Pod: "api-1", Container: "app", Contains: "error"})

	// Assert
	require.NoError(t, err)
	require.Contains(t, q, ` pod:="api-1"`)
	require.Contains(t, q, ` container:="app"`)
	require.Contains(t, q, ` _msg:~"error"`)
}

func TestLogFilter_keepsHostileInputInsideQuotedLiterals(t *testing.T) {
	// Arrange
	hostile := `x" or namespace:="env-other" | delete {` + "\n"

	// Act
	q, err := logFilter(logTarget{EnvironmentID: testEnvID, WorkloadKind: "application", WorkloadID: testAppID, Contains: hostile, Pod: "p"})

	// Assert
	require.NoError(t, err)
	// The filter still has exactly the pinned namespace and no pipe outside a
	// quoted literal: every hostile quote is escaped.
	require.Equal(t, 1, strings.Count(unquotedPart(q), "namespace:="))
	require.NotContains(t, unquotedPart(q), "|")
	require.NotContains(t, unquotedPart(q), "delete")
}

func TestLogFilter_escapesRegexMetacharactersInContains(t *testing.T) {
	// Act
	q, err := logFilter(logTarget{EnvironmentID: testEnvID, WorkloadKind: "application", WorkloadID: testAppID, Contains: ".*"})

	// Assert
	require.NoError(t, err)
	require.Contains(t, q, `_msg:~"\\.\\*"`)
}

func TestLogFilter_rejectsMalformedIdentifiersAndPodNames(t *testing.T) {
	cases := map[string]logTarget{
		"environment id with quote": {EnvironmentID: `a"b`, WorkloadKind: "application", WorkloadID: testAppID},
		"empty environment id":      {WorkloadKind: "application", WorkloadID: testAppID},
		"workload id with space":    {EnvironmentID: testEnvID, WorkloadKind: "application", WorkloadID: "a b"},
		"empty workload id":         {EnvironmentID: testEnvID, WorkloadKind: "application"},
		"unsupported workload kind": {EnvironmentID: testEnvID, WorkloadKind: "database", WorkloadID: testAppID},
		"pod with uppercase":        {EnvironmentID: testEnvID, WorkloadKind: "application", WorkloadID: testAppID, Pod: "Api"},
		"container with slash":      {EnvironmentID: testEnvID, WorkloadKind: "application", WorkloadID: testAppID, Container: "a/b"},
		"over-long environment id":  {EnvironmentID: strings.Repeat("a", 64), WorkloadKind: "application", WorkloadID: testAppID},
	}
	for name, target := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			_, err := logFilter(target)

			// Assert
			require.ErrorIs(t, err, ErrInvalidArgument)
		})
	}
}

func TestPromQL_everyMetricPinsTheWorkload(t *testing.T) {
	metrics := []workloadobsv1.WorkloadMetric{
		workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_REQUEST_RATE,
		workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_ERROR_RATE,
		workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_LATENCY_P50,
		workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_LATENCY_P95,
		workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_LATENCY_P99,
		workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_CPU_USAGE,
		workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_MEMORY_USAGE,
		workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_READY_REPLICAS,
	}
	for _, metric := range metrics {
		t.Run(metric.String(), func(t *testing.T) {
			// Act
			q, err := promQuery(metric, testEnvID, "application", testAppID)

			// Assert
			require.NoError(t, err)
			require.Contains(t, q, testAppID)
			require.Regexp(t, `env-`+testEnvID, q)
		})
	}
}

func TestPromQL_trafficMetricsUseTheTraefikServiceSeries(t *testing.T) {
	// Act
	q, err := promQuery(workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_ERROR_RATE, testEnvID, "application", testAppID)

	// Assert: the series exist without Traefik's optional router labels.
	require.NoError(t, err)
	require.Contains(t, q, `traefik_service_requests_total{service=~"`+trafficServiceMatcher("env-"+testEnvID, testAppID)+`"`)
	require.Contains(t, q, `code=~"5.."`)
	require.NotContains(t, q, "traefik_router_")
}

// The label values below were read from a real Traefik on the dev cluster
// (2026-10-06): a Service backend carries a 20-hex hash after the route name,
// Flagger's primary and canary backends carry the port.
func TestTrafficServiceMatcher_matchesEveryBackendShapeOfTheApplicationAndNothingElse(t *testing.T) {
	ns := "env-" + testEnvID
	matcher := regexp.MustCompile("^(?:" + trafficServiceMatcher(ns, testAppID) + ")$")
	cases := map[string]bool{
		ns + "-" + testAppID + "-0bbcee6779b103adfbd6@kubernetescrd":                           true,
		ns + "-" + testAppID + "-primary-8080@kubernetescrd":                                   true,
		ns + "-" + testAppID + "-canary-8080@kubernetescrd":                                    true,
		ns + "-" + testAppID + "@kubernetescrd":                                                false, // the TraefikService apex is a router label
		ns + "-" + testAppID + "x-0bbcee6779b103adfbd6@kubernetescrd":                          false,
		"env-" + uuid.New().String() + "-" + testAppID + "-0bbcee6779b103adfbd6@kubernetescrd": false,
		ns + "-other-0bbcee6779b103adfbd6@kubernetescrd":                                       false,
		ns + "-" + testAppID + "-0bbcee6779b103adfbd6@file":                                    false,
	}
	for label, want := range cases {
		require.Equal(t, want, matcher.MatchString(label), label)
	}
}

func TestPromQL_latencyQuantileMatchesTheMetric(t *testing.T) {
	cases := map[workloadobsv1.WorkloadMetric]string{
		workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_LATENCY_P50: "histogram_quantile(0.5,",
		workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_LATENCY_P95: "histogram_quantile(0.95,",
		workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_LATENCY_P99: "histogram_quantile(0.99,",
	}
	for metric, want := range cases {
		q, err := promQuery(metric, testEnvID, "application", testAppID)
		require.NoError(t, err)
		require.Contains(t, q, want)
	}
}

func TestPromQL_rejectsUnspecifiedMetricAndMalformedIdentifiers(t *testing.T) {
	_, err := promQuery(workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_UNSPECIFIED, testEnvID, "application", testAppID)
	require.ErrorIs(t, err, ErrInvalidArgument)

	_, err = promQuery(workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_CPU_USAGE, testEnvID, "application", `x"} or vector(1) #`)
	require.ErrorIs(t, err, ErrInvalidArgument)

	_, err = promQuery(workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_CPU_USAGE, testEnvID, "job", testAppID)
	require.ErrorIs(t, err, ErrInvalidArgument)
}

// unquotedPart returns q with every double-quoted literal removed, so a test
// can assert on the query's structure alone.
func unquotedPart(q string) string {
	var out strings.Builder
	inQuote, escaped := false, false
	for _, r := range q {
		switch {
		case inQuote && escaped:
			escaped = false
		case inQuote && r == '\\':
			escaped = true
		case r == '"':
			inQuote = !inQuote
		case !inQuote:
			out.WriteRune(r)
		}
	}
	return out.String()
}

func TestLogFilter_rejectsAnOverlongContains(t *testing.T) {
	// Act
	_, err := logFilter(logTarget{EnvironmentID: testEnvID, WorkloadKind: "application", WorkloadID: testAppID, Contains: strings.Repeat("a", maxContainsBytes+1)})
	_, okErr := logFilter(logTarget{EnvironmentID: testEnvID, WorkloadKind: "application", WorkloadID: testAppID, Contains: strings.Repeat("a", maxContainsBytes)})

	// Assert
	require.ErrorIs(t, err, ErrInvalidArgument)
	require.NoError(t, okErr)
}

func TestPromQL_functionTrafficMetricsUseTheKnativeQueueProxySeries(t *testing.T) {
	// Arrange
	cases := map[workloadobsv1.WorkloadMetric][]string{
		workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_REQUEST_RATE: {`kn_serving_invocation_duration_seconds_count{`},
		workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_ERROR_RATE:   {`kn_serving_invocation_duration_seconds_count{`, `http_response_status_code=~"5.."`},
		workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_LATENCY_P95:  {`histogram_quantile(0.95,`, `kn_serving_invocation_duration_seconds_bucket{`},
	}
	for metric, wants := range cases {
		t.Run(metric.String(), func(t *testing.T) {
			// Act
			q, err := promQuery(metric, testEnvID, "function", testAppID)

			// Assert
			require.NoError(t, err)
			for _, want := range wants {
				require.Contains(t, q, want)
			}
			require.Contains(t, q, `namespace="env-`+testEnvID+`"`)
			require.Contains(t, q, `workload_id="`+testAppID+`"`)
			require.NotContains(t, q, "traefik_")
		})
	}
}

func TestPromQL_functionResourceMetricsMatchTheRevisionPodsOfTheFunctionOnly(t *testing.T) {
	// Act
	cpu, err := promQuery(workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_CPU_USAGE, testEnvID, "function", testAppID)
	require.NoError(t, err)
	ready, err := promQuery(workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_READY_REPLICAS, testEnvID, "function", testAppID)
	require.NoError(t, err)

	// Assert
	require.Contains(t, cpu, `pod=~"`+testAppID+`-fnv-[a-z0-9]+-deployment-[a-z0-9]+-[a-z0-9]+"`)
	require.Contains(t, ready, `deployment=~"`+testAppID+`-fnv-[a-z0-9]+-deployment"`)
}

// Some kubelets (kind's, and every gVisor Pod) export cAdvisor series for the Pod's cgroup only,
// with no container label; selecting container!="" then returns nothing. container="" matches the
// Pod-level series everywhere, which already sums the Pod's containers.
func TestPromQL_cpuAndMemoryReadThePodLevelCadvisorSeries(t *testing.T) {
	for _, kind := range []string{"application", "function"} {
		for _, metric := range []workloadobsv1.WorkloadMetric{
			workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_CPU_USAGE,
			workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_MEMORY_USAGE,
		} {
			t.Run(kind+"/"+metric.String(), func(t *testing.T) {
				// Act
				q, err := promQuery(metric, testEnvID, kind, testAppID)

				// Assert
				require.NoError(t, err)
				require.Contains(t, q, `container=""`)
				require.NotContains(t, q, `container!=`)
			})
		}
	}
}

func TestLogFilter_matchesOnlyLinesAtOrAboveTheMinimumLevel(t *testing.T) {
	lines := []struct {
		message string
		// lowest minimum level that still returns the line; 0 means none does.
		level workloadobsv1.LogLevel
	}{
		{`{"level":"error","msg":"boom"}`, workloadobsv1.LogLevel_LOG_LEVEL_ERROR},
		{`{"severity": "CRITICAL"}`, workloadobsv1.LogLevel_LOG_LEVEL_ERROR},
		{`{"level":50,"msg":"pino"}`, workloadobsv1.LogLevel_LOG_LEVEL_ERROR},
		{`time=2026-12-24T00:00:00Z level=ERROR msg=boom`, workloadobsv1.LogLevel_LOG_LEVEL_ERROR},
		{`ERROR:root:boom`, workloadobsv1.LogLevel_LOG_LEVEL_ERROR},
		{`2026/12/24 00:00:00 [error] upstream failed`, workloadobsv1.LogLevel_LOG_LEVEL_ERROR},
		{`2026-12-24 00:00:00 FATAL out of memory`, workloadobsv1.LogLevel_LOG_LEVEL_ERROR},
		{`{"level":"warn"}`, workloadobsv1.LogLevel_LOG_LEVEL_WARN},
		{`{"level":40}`, workloadobsv1.LogLevel_LOG_LEVEL_WARN},
		{`lvl="warning" msg=slow`, workloadobsv1.LogLevel_LOG_LEVEL_WARN},
		{`[WARN] slow`, workloadobsv1.LogLevel_LOG_LEVEL_WARN},
		{`{"level":"info"}`, workloadobsv1.LogLevel_LOG_LEVEL_INFO},
		{`INFO listening on :8080`, workloadobsv1.LogLevel_LOG_LEVEL_INFO},
		{`{"level":"debug"}`, 0},
		{`{"level":500}`, 0},
		{`finished with 0 errors`, 0},
		{`loglevel=errors`, 0},
		{`TERRORIST`, 0},
		{`listening on :8080`, 0},
	}
	for _, minimum := range []workloadobsv1.LogLevel{
		workloadobsv1.LogLevel_LOG_LEVEL_INFO,
		workloadobsv1.LogLevel_LOG_LEVEL_WARN,
		workloadobsv1.LogLevel_LOG_LEVEL_ERROR,
	} {
		// Arrange
		q, err := logFilter(logTarget{EnvironmentID: testEnvID, WorkloadKind: "application", WorkloadID: testAppID, MinLevel: minimum})
		require.NoError(t, err)
		_, literal, found := strings.Cut(q, " _msg:~")
		require.True(t, found, q)
		pattern, err := strconv.Unquote(literal)
		require.NoError(t, err)
		re := regexp.MustCompile(pattern)

		for _, line := range lines {
			// Act
			got := re.MatchString(line.message)

			// Assert
			require.Equal(t, line.level >= minimum, got, "minimum %s, line %q", minimum, line.message)
		}
	}
}

func TestLogFilter_rejectsAnUnknownLevel(t *testing.T) {
	_, err := logFilter(logTarget{EnvironmentID: testEnvID, WorkloadKind: "application", WorkloadID: testAppID, MinLevel: 99})

	require.ErrorIs(t, err, ErrInvalidArgument)
}

func TestLogFilter_acceptsAJob(t *testing.T) {
	// Act
	q, err := logFilter(logTarget{EnvironmentID: testEnvID, WorkloadKind: "job", WorkloadID: testAppID})

	// Assert
	require.NoError(t, err)
	require.Contains(t, q, `workload_kind:="job"`)
	require.Contains(t, q, `workload_id:="`+testAppID+`"`)
}

func TestKindName_knowsAJob(t *testing.T) {
	// Act
	kind, err := kindName(workloadobsv1.WorkloadKind_WORKLOAD_KIND_JOB)

	// Assert
	require.NoError(t, err)
	require.Equal(t, "job", kind)
}
