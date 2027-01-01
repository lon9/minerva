package workloadobs

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"time"
)

// maxMetricBodyBytes caps a range-query response: 11,000 points is well under it.
const maxMetricBodyBytes = 4 << 20

// maxVectorBodyBytes caps an instant-query response that returns one series per
// Project and service: tens of thousands of series fit well under it.
const maxVectorBodyBytes = 16 << 20

// Prometheus reads a workload cluster's Prometheus through the apiserver's
// service proxy.
type Prometheus struct {
	transport ClusterTransport
	target    ProxyTarget
}

var _ MetricSource = (*Prometheus)(nil)

// NewPrometheus reads the Service at target in every cluster transport serves.
func NewPrometheus(transport ClusterTransport, target ProxyTarget) *Prometheus {
	return &Prometheus{transport: transport, target: target}
}

type promResponse struct {
	Status string `json:"status"`
	Data   struct {
		Result []struct {
			Values [][2]json.RawMessage `json:"values"`
		} `json:"result"`
	} `json:"data"`
}

func (p *Prometheus) QueryRange(ctx context.Context, clusterID, promQL string, start, end time.Time, step time.Duration) ([]MetricPoint, error) {
	params := url.Values{
		"query": {promQL},
		"start": {strconv.FormatInt(start.Unix(), 10)},
		"end":   {strconv.FormatInt(end.Unix(), 10)},
		"step":  {strconv.FormatFloat(step.Seconds(), 'f', -1, 64)},
	}
	resp, err := proxyGet(ctx, p.transport, clusterID, p.target, "/api/v1/query_range", params)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var body promResponse
	if err := json.NewDecoder(capBody(resp.Body, maxMetricBodyBytes)).Decode(&body); err != nil {
		return nil, fmt.Errorf("%w: undecodable prometheus response", ErrBackendUnavailable)
	}
	if body.Status != "success" {
		return nil, fmt.Errorf("%w: prometheus query failed", ErrBackendUnavailable)
	}
	if len(body.Data.Result) == 0 {
		return nil, nil
	}
	var points []MetricPoint
	for _, pair := range body.Data.Result[0].Values {
		point, ok, err := decodeSample(pair)
		if err != nil {
			return nil, err
		}
		if ok {
			points = append(points, point)
		}
	}
	return points, nil
}

// decodeSample parses one [unix seconds, "value"] pair. ok is false for a NaN
// or infinite sample, which the API leaves out (an error ratio over no traffic
// is NaN).
func decodeSample(pair [2]json.RawMessage) (MetricPoint, bool, error) {
	var ts float64
	var raw string
	if err := json.Unmarshal(pair[0], &ts); err != nil {
		return MetricPoint{}, false, fmt.Errorf("%w: undecodable sample time", ErrBackendUnavailable)
	}
	if err := json.Unmarshal(pair[1], &raw); err != nil {
		return MetricPoint{}, false, fmt.Errorf("%w: undecodable sample value", ErrBackendUnavailable)
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return MetricPoint{}, false, fmt.Errorf("%w: undecodable sample value", ErrBackendUnavailable)
	}
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return MetricPoint{}, false, nil
	}
	// Prometheus timestamps have millisecond precision.
	return MetricPoint{Time: time.UnixMilli(int64(math.Round(ts * 1000))).UTC(), Value: value}, true, nil
}

type promInstantResponse struct {
	Status string `json:"status"`
	Data   struct {
		Result []struct {
			Value [2]json.RawMessage `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

// QueryInstant evaluates promQL now and returns the first series' sample. ok is
// false when the query matches nothing or yields NaN/Inf (for example a ratio
// over no data), so a caller can tell "no data" from a zero.
func (p *Prometheus) QueryInstant(ctx context.Context, clusterID, promQL string) (MetricPoint, bool, error) {
	resp, err := proxyGet(ctx, p.transport, clusterID, p.target, "/api/v1/query", url.Values{"query": {promQL}})
	if err != nil {
		return MetricPoint{}, false, err
	}
	defer resp.Body.Close()

	var body promInstantResponse
	if err := json.NewDecoder(capBody(resp.Body, maxMetricBodyBytes)).Decode(&body); err != nil {
		return MetricPoint{}, false, fmt.Errorf("%w: undecodable prometheus response", ErrBackendUnavailable)
	}
	if body.Status != "success" {
		return MetricPoint{}, false, fmt.Errorf("%w: prometheus query failed", ErrBackendUnavailable)
	}
	if len(body.Data.Result) == 0 {
		return MetricPoint{}, false, nil
	}
	return decodeSample(body.Data.Result[0].Value)
}

// VectorSample is one series of an instant-query result.
type VectorSample struct {
	Labels map[string]string
	Value  float64
}

type promVectorResponse struct {
	Status string `json:"status"`
	Data   struct {
		Result []struct {
			Metric map[string]string  `json:"metric"`
			Value  [2]json.RawMessage `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

// QueryVector evaluates promQL at the given time and returns every series it
// yields, with its labels. NaN and infinite samples are left out. Unlike
// QueryInstant it keeps all series, so a caller can group by label.
func (p *Prometheus) QueryVector(ctx context.Context, clusterID, promQL string, at time.Time) ([]VectorSample, error) {
	params := url.Values{"query": {promQL}, "time": {strconv.FormatInt(at.Unix(), 10)}}
	resp, err := proxyGet(ctx, p.transport, clusterID, p.target, "/api/v1/query", params)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var body promVectorResponse
	if err := json.NewDecoder(capBody(resp.Body, maxVectorBodyBytes)).Decode(&body); err != nil {
		return nil, fmt.Errorf("%w: undecodable prometheus response", ErrBackendUnavailable)
	}
	if body.Status != "success" {
		return nil, fmt.Errorf("%w: prometheus query failed", ErrBackendUnavailable)
	}
	var out []VectorSample
	for _, r := range body.Data.Result {
		point, ok, err := decodeSample(r.Value)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, VectorSample{Labels: r.Metric, Value: point.Value})
		}
	}
	return out, nil
}
