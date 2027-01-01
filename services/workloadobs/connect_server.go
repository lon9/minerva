package workloadobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/keyedlimit"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/permcheck"
	"github.com/lon9/minerva/pkg/tokenlifetime"
	workloadobsv1 "github.com/lon9/minerva/proto/paas/workloadobs/v1"
	"github.com/lon9/minerva/proto/paas/workloadobs/v1/workloadobsv1connect"
)

// Server implements workloadobsv1connect.WorkloadObservabilityServiceHandler.
type Server struct {
	authz   permcheck.Checker
	audit   auditlog.Recorder
	cluster kubeclient.EnvironmentClusterLookup
	logs    LogSource
	metrics MetricSource
	// verifier confirms a workload exists in its Environment (IMP-40); nil skips the check.
	verifier WorkloadVerifier
	limits   Limits
	follows  *keyedlimit.Limiter
	now      func() time.Time
	// shutdown ends follow streams when the process is stopping: an HTTP drain
	// waits for in-flight handlers, and a follow would otherwise hold it for up
	// to FollowMaxDuration.
	shutdown context.Context
	logger   *slog.Logger
}

var _ workloadobsv1connect.WorkloadObservabilityServiceHandler = (*Server)(nil)

// ServerOption customises a Server.
type ServerOption func(*Server)

// WithLimits replaces DefaultLimits.
func WithLimits(l Limits) ServerOption {
	return func(s *Server) { s.limits = l; s.follows = keyedlimit.New(l.FollowPerProject) }
}

// WithWorkloadVerifier makes a read of a workload that does not exist fail with
// NOT_FOUND instead of returning an empty result. Without it the check is skipped.
func WithWorkloadVerifier(v WorkloadVerifier) ServerOption {
	return func(s *Server) { s.verifier = v }
}

// verifyWorkload runs after the Environment check, so a caller learns nothing
// about workloads of an Environment it cannot read.
func (s *Server) verifyWorkload(ctx context.Context, projectID, environmentID string, kind workloadobsv1.WorkloadKind, workloadID string) error {
	if s.verifier == nil {
		return nil
	}
	return s.connectError(ctx, s.verifier.VerifyWorkload(ctx, projectID, environmentID, kind, workloadID))
}

// WithShutdownContext ends every follow stream when ctx ends. Pass the process
// context, so a SIGTERM drains promptly.
func WithShutdownContext(ctx context.Context) ServerOption {
	return func(s *Server) { s.shutdown = ctx }
}

// WithClock replaces time.Now, for tests.
func WithClock(now func() time.Time) ServerOption { return func(s *Server) { s.now = now } }

// WithAuditRecorder makes the Server record an outcome=denied event when a caller lacks a
// permission (ADR-0133). Without it, or with a nil recorder, nothing is recorded. Recording
// never changes an RPC's result.
func WithAuditRecorder(r auditlog.Recorder) ServerOption {
	return func(s *Server) {
		if r != nil {
			s.audit = r
		}
	}
}

// WithLogger replaces slog.Default.
func WithLogger(l *slog.Logger) ServerOption { return func(s *Server) { s.logger = l } }

// NewServer wires a Server. authz is typically a *pkg/authz.Client (ADR-0012).
// cluster resolves an Environment to its workload cluster and is also the check
// that the Environment belongs to the request's Project: it answers
// kubeclient.ErrScopeNotFound for any other pairing (workload-observability-
// design.md 3章, 環境の実在・所属の確認).
func NewServer(authz permcheck.Checker, cluster kubeclient.EnvironmentClusterLookup, logs LogSource, metrics MetricSource, opts ...ServerOption) *Server {
	limits := DefaultLimits()
	s := &Server{
		authz: authz, audit: auditlog.Discard, cluster: cluster, logs: logs, metrics: metrics,
		limits: limits, follows: keyedlimit.New(limits.FollowPerProject),
		now: time.Now, logger: slog.Default(), shutdown: context.Background(),
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// requirePermission denies unless the caller holds permissionKey on projectID.
// It runs before anything that reveals whether an Environment exists.
func (s *Server) requirePermission(ctx context.Context, projectID, permissionKey string) error {
	return permcheck.Require(ctx, s.logger, s.authz, "workloadobs", projectID, permissionKey, permcheck.WithDeniedAudit(s.audit))
}

// logRequest is what GetWorkloadLogs and QueryWorkloadLogs share.
type logRequest struct {
	projectID, environmentID, workloadID string
	kind                                 workloadobsv1.WorkloadKind
	pod, container, contains             string
	minLevel                             workloadobsv1.LogLevel
	start, end                           *timestamppb.Timestamp
	limit                                int32
	follow                               bool
}

// planLogs authorises the caller, validates the request and resolves the
// Environment's cluster, in that order, so an unauthorised caller learns
// nothing about which Environments exist. Errors are ready to return.
func (s *Server) planLogs(ctx context.Context, r logRequest) (clusterID string, q LogQuery, err error) {
	if err := s.requirePermission(ctx, r.projectID, PermissionLogsRead); err != nil {
		return "", LogQuery{}, err
	}
	kind, err := kindName(r.kind)
	if err != nil {
		return "", LogQuery{}, s.connectError(ctx, err)
	}
	filter, err := logFilter(logTarget{
		EnvironmentID: r.environmentID, WorkloadKind: kind, WorkloadID: r.workloadID,
		Pod: r.pod, Container: r.container, Contains: r.contains, MinLevel: r.minLevel,
	})
	if err != nil {
		return "", LogQuery{}, s.connectError(ctx, err)
	}
	now := s.now()
	from := r.start
	if r.follow {
		from = s.limits.followStart(from, now)
	}
	start, end, err := s.limits.logRange(from, r.end, now)
	if err != nil {
		return "", LogQuery{}, s.connectError(ctx, err)
	}
	clusterID, err = s.cluster(ctx, r.projectID, r.environmentID)
	if err != nil {
		return "", LogQuery{}, s.connectError(ctx, err)
	}
	if err := s.verifyWorkload(ctx, r.projectID, r.environmentID, r.kind, r.workloadID); err != nil {
		return "", LogQuery{}, err
	}
	return clusterID, LogQuery{Filter: filter, Start: start, End: end, Limit: s.limits.logLimit(r.limit)}, nil
}

// queryLines runs the history read under the per-query timeout.
func (s *Server) queryLines(ctx context.Context, clusterID string, q LogQuery) ([]LogLine, error) {
	queryCtx, cancel := context.WithTimeout(ctx, s.limits.QueryTimeout)
	defer cancel()
	lines, err := s.logs.Query(queryCtx, clusterID, q)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return lines, nil
}

func (s *Server) GetWorkloadLogs(ctx context.Context, req *workloadobsv1.GetWorkloadLogsRequest, stream workloadobsv1connect.WorkloadObservabilityServiceGetWorkloadLogsServerStream) error {
	msg := req
	clusterID, q, err := s.planLogs(ctx, logRequest{
		projectID: msg.GetProjectId(), environmentID: msg.GetEnvironmentId(), workloadID: msg.GetWorkloadId(),
		kind: msg.GetWorkloadKind(), pod: msg.GetPod(), container: msg.GetContainer(), contains: msg.GetContains(), minLevel: msg.GetMinLevel(),
		start: msg.GetStartTime(), end: logEnd(msg), limit: msg.GetLimit(), follow: msg.GetFollow(),
	})
	if err != nil {
		return err
	}
	if msg.GetFollow() {
		release, ok := s.follows.Acquire(msg.GetProjectId())
		if !ok {
			return connect.NewError(connect.CodeResourceExhausted, "workloadobs: too many concurrent follow streams for this project")
		}
		defer release()
	}

	lines, err := s.queryLines(ctx, clusterID, q)
	if err != nil {
		return err
	}
	for _, line := range lines {
		if err := stream.Send(logEntry(line)); err != nil {
			return err
		}
	}
	if !msg.GetFollow() {
		return nil
	}
	return s.followLogs(ctx, stream, clusterID, q, lines)
}

// QueryWorkloadLogs is GetWorkloadLogs without follow, as one unary response.
func (s *Server) QueryWorkloadLogs(ctx context.Context, req *workloadobsv1.QueryWorkloadLogsRequest) (*workloadobsv1.QueryWorkloadLogsResponse, error) {
	msg := req
	clusterID, q, err := s.planLogs(ctx, logRequest{
		projectID: msg.GetProjectId(), environmentID: msg.GetEnvironmentId(), workloadID: msg.GetWorkloadId(),
		kind: msg.GetWorkloadKind(), pod: msg.GetPod(), container: msg.GetContainer(), contains: msg.GetContains(), minLevel: msg.GetMinLevel(),
		start: msg.GetStartTime(), end: msg.GetEndTime(), limit: msg.GetLimit(),
	})
	if err != nil {
		return nil, err
	}
	lines, err := s.queryLines(ctx, clusterID, q)
	if err != nil {
		return nil, err
	}
	entries := make([]*workloadobsv1.LogEntry, 0, len(lines))
	for _, line := range lines {
		entries = append(entries, logEntry(line))
	}
	return &workloadobsv1.QueryWorkloadLogsResponse{Entries: entries}, nil
}

// logEnd is the request's end, which a follow stream ignores: it reads up to
// now and then tails.
func logEnd(msg *workloadobsv1.GetWorkloadLogsRequest) *timestamppb.Timestamp {
	if msg.GetFollow() {
		return nil
	}
	return msg.GetEndTime()
}

// followLagWindow is how long after it was written a line may still be ingested. A follow
// reads that much again behind its history read.
const followLagWindow = 30 * time.Second

// sentLines is what the history read sent of the window the tail reads again.
type sentLines struct {
	from  time.Time
	count map[LogLine]int
}

// newSentLines keeps the lines of history inside followLagWindow. The window does not reach
// behind the request's start, or behind the oldest line of a history cut at its limit.
func newSentLines(q LogQuery, history []LogLine) sentLines {
	from := q.End.Add(-followLagWindow)
	if from.Before(q.Start) {
		from = q.Start
	}
	if len(history) >= q.Limit && len(history) > 0 && history[0].Time.After(from) {
		from = history[0].Time
	}
	s := sentLines{from: from, count: map[LogLine]int{}}
	for _, line := range history {
		if !line.Time.Before(from) {
			s.count[line]++
		}
	}
	return s
}

// skip reports whether the tail's line is older than the window or was already sent.
func (s sentLines) skip(line LogLine) bool {
	if line.Time.Before(s.from) {
		return true
	}
	if s.count[line] == 0 {
		return false
	}
	s.count[line]--
	return true
}

// followLogs streams new lines until FollowMaxDuration, the caller's token
// expiring, the client leaving or a failure. The stream is authenticated only
// when it opens, so it ends with the token (ADR-0139) and says so, for the
// client to follow again. A line written just before the history read can be
// ingested after it, so the tail reads followLagWindow again and leaves out what
// the history sent.
func (s *Server) followLogs(ctx context.Context, stream logSender, clusterID string, q LogQuery, history []LogLine) error {
	var authorization string
	if info, ok := connect.CallInfoForServerContext(ctx); ok {
		authorization = info.RequestHeader().Get("Authorization")
	}
	lifetime := tokenlifetime.Remaining(authorization, time.Now(), s.limits.FollowMaxDuration)
	tailCtx, cancel := context.WithTimeout(ctx, lifetime)
	defer cancel()
	stopOnShutdown := context.AfterFunc(s.shutdown, cancel)
	defer stopOnShutdown()

	sent := newSentLines(q, history)
	var sendErr error
	err := s.logs.Tail(tailCtx, clusterID, q.Filter, s.now().Sub(sent.from), func(line LogLine) error {
		if sent.skip(line) {
			return nil
		}
		sendErr = stream.Send(logEntry(line))
		return sendErr
	})
	switch {
	case sendErr != nil:
		// The client went away; that is not a service failure to log.
		return sendErr
	case lifetime < s.limits.FollowMaxDuration && errors.Is(tailCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil:
		return connect.NewError(connect.CodeDeadlineExceeded, "workloadobs: the access token expired; follow again to continue")
	case err != nil:
		return s.connectError(ctx, err)
	}
	return nil
}

func logEntry(l LogLine) *workloadobsv1.LogEntry {
	return &workloadobsv1.LogEntry{Time: timestamppb.New(l.Time), Pod: l.Pod, Container: l.Container, Message: l.Message}
}

func (s *Server) GetWorkloadMetrics(ctx context.Context, req *workloadobsv1.GetWorkloadMetricsRequest) (*workloadobsv1.GetWorkloadMetricsResponse, error) {
	msg := req
	if err := s.requirePermission(ctx, msg.GetProjectId(), PermissionMetricsRead); err != nil {
		return nil, err
	}
	kind, err := kindName(msg.GetWorkloadKind())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	query, err := promQuery(msg.GetMetric(), msg.GetEnvironmentId(), kind, msg.GetWorkloadId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	if msg.GetStartTime() == nil || msg.GetEndTime() == nil {
		return nil, s.connectError(ctx, errors.Join(ErrInvalidArgument, errors.New("start and end are required")))
	}
	start, end := msg.GetStartTime().AsTime(), msg.GetEndTime().AsTime()
	step, err := s.limits.metricsStep(start, end, msg.GetStepSeconds())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	clusterID, err := s.cluster(ctx, msg.GetProjectId(), msg.GetEnvironmentId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	if err := s.verifyWorkload(ctx, msg.GetProjectId(), msg.GetEnvironmentId(), msg.GetWorkloadKind(), msg.GetWorkloadId()); err != nil {
		return nil, err
	}

	queryCtx, cancel := context.WithTimeout(ctx, s.limits.QueryTimeout)
	defer cancel()
	points, err := s.metrics.QueryRange(queryCtx, clusterID, query, start, end, step)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*workloadobsv1.MetricPoint, len(points))
	for i, p := range points {
		out[i] = &workloadobsv1.MetricPoint{Time: timestamppb.New(p.Time), Value: p.Value}
	}
	return &workloadobsv1.GetWorkloadMetricsResponse{Points: out}, nil
}

// connectError maps a service error to a Connect code. Backend and internal
// detail is logged and never returned: it can name internal addresses.
func (s *Server) connectError(ctx context.Context, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return connect.NewError(connect.CodeCanceled, "workloadobs: request canceled")
	case errors.Is(err, context.DeadlineExceeded):
		return connect.NewError(connect.CodeDeadlineExceeded, "workloadobs: query timed out")
	case errors.Is(err, ErrInvalidArgument):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, ErrWorkloadNotFound):
		return connect.NewError(connect.CodeNotFound, "workloadobs: workload not found in environment")
	case errors.Is(err, kubeclient.ErrScopeNotFound):
		return connect.NewError(connect.CodeNotFound, "workloadobs: environment not found in project")
	case errors.Is(err, ErrBackendUnavailable):
		s.logger.ErrorContext(ctx, "workloadobs: observability backend unavailable", "error", err)
		return connect.NewError(connect.CodeUnavailable, "workloadobs: observability backend unavailable")
	default:
		return connecterr.Internal(ctx, s.logger, "workloadobs", err)
	}
}

// logSender is the send side of a GetWorkloadLogs stream.
type logSender interface {
	Send(*workloadobsv1.LogEntry) error
}
