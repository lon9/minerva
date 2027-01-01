package manifest

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect/v2"

	manifestv1 "github.com/lon9/minerva/proto/paas/manifest/v1"
	"github.com/lon9/minerva/proto/paas/manifest/v1/manifestv1connect"
	engine "github.com/lon9/minerva/sdk/go/manifest"
)

var (
	errPlanChanged   = errors.New("manifest: the plan changed since it was confirmed; nothing was written, plan again")
	errNeedsReplace  = errors.New("manifest: a resource would have to be deleted and recreated, which is not supported here; nothing was written")
	errTokenExpiring = errors.New("manifest: your session is about to expire, so no further resource was started; plan again and apply the rest")
)

// ApplyManifest applies the manifest if it still plans to what plan_hash names,
// reporting each resource as it finishes. Errors before the first write are RPC
// errors; after that the stream ends with ApplyFinished.
func (s *Server) ApplyManifest(ctx context.Context, req *manifestv1.ApplyManifestRequest, stream manifestv1connect.ManifestServiceApplyManifestServerStream) error {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionApply); err != nil {
		return err
	}
	if req.GetPlanHash() == "" {
		return connect.NewError(connect.CodeInvalidArgument, "manifest: plan_hash is required; call PlanManifest first")
	}
	release, err := s.acquire(ctx)
	if err != nil {
		return err
	}
	defer release()
	// The checks before the stream starts are as bounded as a plan is. The
	// plan the apply itself makes runs under ApplyTimeout.
	planCtx, cancel := context.WithTimeout(ctx, s.limits.PlanTimeout)
	defer cancel()
	r, err := s.prepare(planCtx, req)
	if err != nil {
		return err
	}
	defer r.backend.Close()

	disabled, err := s.disabledServices(planCtx, r, req.GetProjectId())
	if err != nil {
		return err
	}
	if len(disabled) > 0 {
		return connect.Errorf(connect.CodeFailedPrecondition, "manifest: enable these services on the Project first, then plan again: %v", disabled)
	}
	// The response headers reach the browser with the first message.
	if err := stream.Send(heartbeat()); err != nil {
		return err
	}
	return s.stream(ctx, req.GetPlanHash(), r, stream)
}

// stream runs the apply beside the one goroutine that writes to the stream. The
// apply stops when the caller goes away.
func (s *Server) stream(ctx context.Context, planHash string, r run, stream manifestv1connect.ManifestServiceApplyManifestServerStream) error {
	ctx, cancel := context.WithTimeout(ctx, s.limits.ApplyTimeout)
	defer cancel()

	events := make(chan *manifestv1.ApplyManifestResponse)
	var (
		result   engine.Result
		applyErr error
	)
	go func() {
		defer close(events)
		result, applyErr = s.apply(ctx, planHash, r, func(m *manifestv1.ApplyManifestResponse) {
			select {
			case events <- m:
			case <-ctx.Done():
			}
		})
	}()
	// The backend must not be closed under a running apply.
	drain := func() {
		cancel()
		for range events {
		}
	}

	ticker := time.NewTicker(s.limits.HeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if err := stream.Send(heartbeat()); err != nil {
				drain()
				return err
			}
		case m, ok := <-events:
			if !ok {
				return s.finish(ctx, r.token, result, applyErr, stream)
			}
			if err := stream.Send(m); err != nil {
				drain()
				return err
			}
		}
	}
}

func (s *Server) apply(ctx context.Context, planHash string, r run, send func(*manifestv1.ApplyManifestResponse)) (engine.Result, error) {
	opts := engine.ApplyOptions{
		Marking:      engine.Marking{Manager: r.marker},
		PollInterval: s.limits.PollInterval,
		ConfirmPlan: func(p engine.Plan) error {
			hash, err := engine.PlanHash(p)
			if err != nil {
				return err
			}
			if hash != planHash {
				return errPlanChanged
			}
			for _, e := range p.Entries {
				if e.Change.Action == engine.ActionReplace {
					return errNeedsReplace
				}
			}
			send(&manifestv1.ApplyManifestResponse{Event: &manifestv1.ApplyManifestResponse_Started{
				Started: &manifestv1.ApplyStarted{Total: int32(len(p.Entries))},
			}})
			return nil
		},
		BeforeResource: func(engine.Resolved) error {
			if left, ok := remaining(r.token, time.Now()); ok && left < s.limits.MinTokenTTL {
				return errTokenExpiring
			}
			return nil
		},
		OnOutcome: func(o engine.Outcome) { send(s.outcome(ctx, o, r.token)) },
	}
	return engine.Apply(ctx, r.backend.Finder, r.backend.Executor, r.rs, opts)
}

func (s *Server) outcome(ctx context.Context, o engine.Outcome, token string) *manifestv1.ApplyManifestResponse {
	message := o.Message
	if o.Err != nil {
		message = publicMessage(o.Err, token)
		s.logger.InfoContext(ctx, "manifest: resource failed", "kind", o.Kind, "name", o.Name, "error", message)
	}
	return &manifestv1.ApplyManifestResponse{Event: &manifestv1.ApplyManifestResponse_Result{Result: &manifestv1.ResourceResult{
		Kind: string(o.Kind), Name: o.Name, Environment: o.Environment, Status: resourceStatuses[o.Status], Message: message,
	}}}
}

// finish turns the end of the apply into the end of the stream.
func (s *Server) finish(ctx context.Context, token string, result engine.Result, err error, stream manifestv1connect.ManifestServiceApplyManifestServerStream) error {
	switch {
	case errors.Is(err, errPlanChanged):
		return connect.NewError(connect.CodeAborted, err.Error())
	case errors.Is(err, errNeedsReplace):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error())
	case err != nil && len(result.Outcomes) == 0:
		return connectError(ctx, err, token)
	}
	done := &manifestv1.ApplyFinished{Converged: err == nil}
	for _, o := range result.Outcomes {
		switch o.Status {
		case engine.StatusPending, engine.StatusFailed, engine.StatusSkipped:
			done.Converged = false
		}
	}
	switch {
	case errors.Is(err, errTokenExpiring):
		done.Message = err.Error()
	case !done.Converged:
		done.Message = "not everything was applied; plan again to see what is left"
	}
	return stream.Send(&manifestv1.ApplyManifestResponse{Event: &manifestv1.ApplyManifestResponse_Finished{Finished: done}})
}

func heartbeat() *manifestv1.ApplyManifestResponse {
	return &manifestv1.ApplyManifestResponse{Event: &manifestv1.ApplyManifestResponse_Heartbeat{Heartbeat: &manifestv1.ApplyHeartbeat{}}}
}
