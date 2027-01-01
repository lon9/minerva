package workloadobs

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strconv"
	"time"
)

// maxLogLineBytes bounds one NDJSON record. The collector truncates a line at
// 16 KiB, so this leaves room for the JSON envelope and the other fields.
const maxLogLineBytes = 1 << 20

// maxLogBodyBytes caps one Query response in total: up to 1,000 lines of at
// most 16 KiB each is far below it. A Tail is not capped, it is bounded by time.
const maxLogBodyBytes = 16 << 20

// VictoriaLogs reads a workload cluster's VictoriaLogs through the apiserver's
// service proxy.
type VictoriaLogs struct {
	transport ClusterTransport
	target    ProxyTarget
}

var _ LogSource = (*VictoriaLogs)(nil)

// NewVictoriaLogs reads the Service at target in every cluster transport serves.
func NewVictoriaLogs(transport ClusterTransport, target ProxyTarget) *VictoriaLogs {
	return &VictoriaLogs{transport: transport, target: target}
}

// logRecord is the part of VictoriaLogs' NDJSON record the API returns.
type logRecord struct {
	Time      string `json:"_time"`
	Message   string `json:"_msg"`
	Pod       string `json:"pod"`
	Container string `json:"container"`
}

func (r logRecord) line() (LogLine, error) {
	t, err := time.Parse(time.RFC3339Nano, r.Time)
	if err != nil {
		return LogLine{}, fmt.Errorf("%w: unparsable log time %q", ErrBackendUnavailable, r.Time)
	}
	return LogLine{Time: t.UTC(), Pod: r.Pod, Container: r.Container, Message: r.Message}, nil
}

func (v *VictoriaLogs) Query(ctx context.Context, clusterID string, q LogQuery) ([]LogLine, error) {
	// sort + limit is a pipe the server appends; the filter before it is the
	// rendered, validated one.
	params := url.Values{
		"query": {q.Filter + " | sort by (_time) desc limit " + strconv.Itoa(q.Limit)},
		"start": {q.Start.UTC().Format(time.RFC3339Nano)},
		"end":   {q.End.UTC().Format(time.RFC3339Nano)},
	}
	resp, err := proxyGet(ctx, v.transport, clusterID, v.target, "/select/logsql/query", params)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var lines []LogLine
	err = scanRecords(capBody(resp.Body, maxLogBodyBytes), func(rec logRecord) error {
		line, err := rec.line()
		if err != nil {
			return err
		}
		lines = append(lines, line)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].Time.Before(lines[j].Time) })
	return lines, nil
}

func (v *VictoriaLogs) Tail(ctx context.Context, clusterID string, filter string, lookback time.Duration, emit func(LogLine) error) error {
	params := url.Values{"query": {filter}, "start_offset": {strconv.FormatInt(lookback.Milliseconds(), 10) + "ms"}}
	resp, err := proxyGet(ctx, v.transport, clusterID, v.target, "/select/logsql/tail", params)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	defer resp.Body.Close()

	err = scanRecords(resp.Body, func(rec logRecord) error {
		line, err := rec.line()
		if err != nil {
			return err
		}
		return emit(line)
	})
	// The stream ends when the caller's context does; that is the normal exit,
	// whatever shape the interrupted read took.
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// scanRecords decodes the NDJSON body and calls fn for each record.
func scanRecords(body io.Reader, fn func(logRecord) error) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64<<10), maxLogLineBytes)
	for scanner.Scan() {
		raw := scanner.Bytes()
		if len(raw) == 0 {
			continue
		}
		var rec logRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			return fmt.Errorf("%w: undecodable log record", ErrBackendUnavailable)
		}
		if err := fn(rec); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("%w: read logs: %w", ErrBackendUnavailable, err)
	}
	return nil
}
