package manifest_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lon9/minerva/pkg/auditlog"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	manifestv1 "github.com/lon9/minerva/proto/paas/manifest/v1"
	"github.com/lon9/minerva/proto/paas/manifest/v1/manifestv1connect"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	engine "github.com/lon9/minerva/sdk/go/manifest"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/manifest"
)

const (
	testProject = "11111111-1111-4111-8111-111111111111"
	topicYAML   = `apiVersion: minerva.dev/v1
kind: Topic
metadata: {name: orders}
spec: {}
---
apiVersion: minerva.dev/v1
kind: Topic
metadata: {name: events}
spec: {}
`
	secretYAML = `apiVersion: minerva.dev/v1
kind: Secret
metadata: {name: token}
spec: {description: api token}
---
apiVersion: minerva.dev/v1
kind: Config
metadata: {name: api-config, environment: prod}
spec:
  secretRefs: [{name: TOKEN, secret: token, version: 1}]
`
)

// fakeAuthz allows unless deny or denied says otherwise.
type fakeAuthz struct {
	denied  []string
	deny    bool
	mu      sync.Mutex
	checked []string
}

func (a *fakeAuthz) CheckPermission(_ context.Context, in *iamv1.CheckPermissionRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.checked = append(a.checked, in.GetPermissionKey()+"@"+in.GetProjectId())
	return &iamv1.CheckPermissionResponse{Allowed: !a.deny && !slices.Contains(a.denied, in.GetPermissionKey())}, nil
}

// fakeControlPlane is the backend of one test: a stateful Finder and Executor.
type fakeControlPlane struct {
	mu        sync.Mutex
	live      map[string]proto.Message
	writes    []string
	disabled  []string
	createErr error
	// onCreate runs inside each Create, for tests that need it to take time.
	onCreate func(ctx context.Context)
	// blockFind makes every lookup wait until the request is given up.
	blockFind bool
	tokens    []string
	forErr    error
}

func newPlane() *fakeControlPlane { return &fakeControlPlane{live: map[string]proto.Message{}} }

func (p *fakeControlPlane) ForToken(_ context.Context, token string) (manifest.Backend, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.tokens = append(p.tokens, token)
	if p.forErr != nil {
		return manifest.Backend{}, p.forErr
	}
	return manifest.Backend{Lookup: p, Finder: p, Executor: p, Services: p, Close: func() {}}, nil
}

func (p *fakeControlPlane) Projects(context.Context) ([]*projectv1.Project, error) {
	return []*projectv1.Project{{ProjectId: testProject, Name: "shop"}, {ProjectId: "22222222-2222-4222-8222-222222222222", Name: "other"}}, nil
}

func (p *fakeControlPlane) Environments(context.Context, string) ([]*projectv1.Environment, error) {
	return []*projectv1.Environment{{EnvironmentId: "e1", Name: "prod"}}, nil
}

func (p *fakeControlPlane) DisabledServices(_ context.Context, _ string, needed []string) ([]string, error) {
	var out []string
	for _, n := range needed {
		for _, d := range p.disabled {
			if n == d {
				out = append(out, n)
			}
		}
	}
	return out, nil
}

func (p *fakeControlPlane) Find(ctx context.Context, res engine.Resolved, _ map[string]string) (proto.Message, error) {
	if p.blockFind {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.live[string(res.Kind)+"/"+res.Metadata.Name], nil
}

func (p *fakeControlPlane) SecretVersions(context.Context, string, string) ([]*secretv1.SecretVersion, error) {
	return nil, nil
}

func (p *fakeControlPlane) Create(ctx context.Context, req proto.Message) error {
	if p.onCreate != nil {
		p.onCreate(ctx)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.createErr != nil {
		return p.createErr
	}
	active := &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE}
	switch r := req.(type) {
	case *pubsubv1.CreateTopicRequest:
		p.live["Topic/"+r.Name] = &pubsubv1.Topic{TopicId: "t-" + r.Name, Name: r.Name, Status: active, Labels: r.Labels}
		p.writes = append(p.writes, "create Topic/"+r.Name)
	default:
		p.writes = append(p.writes, fmt.Sprintf("create %T", req))
	}
	return nil
}

func (p *fakeControlPlane) Update(context.Context, proto.Message) error {
	p.writes = append(p.writes, "update")
	return nil
}

func (p *fakeControlPlane) Delete(context.Context, engine.Resolved, proto.Message) error {
	p.writes = append(p.writes, "delete")
	return nil
}

func (p *fakeControlPlane) written() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.writes...)
}

// jwt is an unsigned token whose exp is ttl from now; the edge verifies tokens,
// the service only reads exp.
func jwt(ttl time.Duration) string {
	payload := fmt.Sprintf(`{"exp":%d}`, time.Now().Add(ttl).Unix())
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"RS256"}`)) + "." + enc([]byte(payload)) + ".sig"
}

type harness struct {
	client manifestv1connect.ManifestServiceClient
	authz  *fakeAuthz
	plane  *fakeControlPlane
	store  *memStore
	audit  *auditSpy
	orgs   *fakeOrgs
}

func newHarness(t *testing.T, limits manifest.Limits) *harness {
	t.Helper()
	h := &harness{authz: &fakeAuthz{}, plane: newPlane(), store: newStore(), audit: &auditSpy{}, orgs: newOrgs()}
	rpc := connect.NewServer()
	manifestv1connect.RegisterManifestServiceHandler(rpc, manifest.NewServer(h.authz, h.plane, manifest.WithLimits(limits), manifest.WithTemplates(h.store), manifest.WithOrganizations(h.orgs), manifest.WithAuditRecorder(h.audit)))
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpc, manifest.HandlerOptions(limits)...)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	h.client = manifestv1connect.NewManifestServiceClient(connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL)))
	return h
}

func callAs(ctx context.Context, token string) context.Context {
	return callAsPrincipal(ctx, "user-1", token)
}

func callAsPrincipal(ctx context.Context, principal, token string) context.Context {
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set(forwardauth.HeaderPrincipalID, principal)
	info.RequestHeader().Set(forwardauth.HeaderPrincipalType, "user")
	if token != "" {
		info.RequestHeader().Set("Authorization", "Bearer "+token)
	}
	return ctx
}

func (h *harness) plan(t *testing.T, yaml string) (*manifestv1.PlanManifestResponse, error) {
	t.Helper()
	return h.client.PlanManifest(callAs(context.Background(), jwt(10*time.Minute)), &manifestv1.PlanManifestRequest{ProjectId: testProject, Manifest: yaml})
}

func (h *harness) apply(t *testing.T, ctx context.Context, yaml, hash string) ([]*manifestv1.ApplyManifestResponse, error) {
	t.Helper()
	stream, err := h.client.ApplyManifest(ctx, &manifestv1.ApplyManifestRequest{ProjectId: testProject, Manifest: yaml, PlanHash: hash})
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	var out []*manifestv1.ApplyManifestResponse
	for {
		msg, err := stream.Receive()
		if err != nil {
			if errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "EOF") {
				return out, nil
			}
			return out, err
		}
		out = append(out, msg)
	}
}

func results(msgs []*manifestv1.ApplyManifestResponse) []manifestv1.ApplyStatus {
	var out []manifestv1.ApplyStatus
	for _, m := range msgs {
		if r := m.GetResult(); r != nil {
			out = append(out, r.GetStatus())
		}
	}
	return out
}

func finished(msgs []*manifestv1.ApplyManifestResponse) *manifestv1.ApplyFinished {
	for _, m := range msgs {
		if f := m.GetFinished(); f != nil {
			return f
		}
	}
	return nil
}

func userCtx() context.Context { return callAs(context.Background(), jwt(10*time.Minute)) }

func TestPermission(t *testing.T) {
	h := newHarness(t, manifest.DefaultLimits)
	h.authz.deny = true

	_, planErr := h.plan(t, topicYAML)
	_, applyErr := h.apply(t, userCtx(), topicYAML, "v1:x")

	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(planErr))
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(applyErr))
	assert.Empty(t, h.plane.tokens, "no backend is dialed for a refused caller")
	assert.Equal(t, []string{"manifest.manifests.apply@" + testProject, "manifest.manifests.apply@" + testProject}, h.authz.checked)
}

func TestPlanManifest(t *testing.T) {
	t.Run("plans with the caller's token and writes nothing", func(t *testing.T) {
		h := newHarness(t, manifest.DefaultLimits)
		token := jwt(10 * time.Minute)

		resp, err := h.client.PlanManifest(callAs(context.Background(), token), &manifestv1.PlanManifestRequest{ProjectId: testProject, Manifest: topicYAML})

		require.NoError(t, err)
		require.Len(t, resp.GetEntries(), 2)
		assert.Equal(t, manifestv1.PlanAction_PLAN_ACTION_CREATE, resp.GetEntries()[0].GetAction())
		assert.True(t, resp.GetHasChanges())
		assert.NotEmpty(t, resp.GetPlanHash())
		assert.Equal(t, []string{token}, h.plane.tokens)
		assert.Empty(t, h.plane.written())
	})

	t.Run("lists disabled services and missing secret versions", func(t *testing.T) {
		h := newHarness(t, manifest.DefaultLimits)
		h.plane.disabled = []string{"secret", "kv"}

		resp, err := h.plan(t, secretYAML)

		require.NoError(t, err)
		assert.Equal(t, []string{"secret"}, resp.GetDisabledServices())
		require.Len(t, resp.GetMissingSecrets(), 1)
		got := resp.GetMissingSecrets()[0]
		assert.Equal(t, "token", got.GetName())
		assert.Equal(t, int32(1), got.GetVersion())
		assert.Equal(t, int32(1), got.GetNextVersion())
		assert.False(t, got.GetExists())
		assert.True(t, got.GetDeclared())
		assert.Equal(t, "api token", got.GetDescription())
	})

	for _, ref := range []string{"other", "22222222-2222-4222-8222-222222222222", "nope"} {
		t.Run("refuses a manifest that names another project "+ref, func(t *testing.T) {
			h := newHarness(t, manifest.DefaultLimits)
			yaml := strings.Replace(topicYAML, "{name: orders}", "{name: orders, project: "+ref+"}", 1)

			_, err := h.plan(t, yaml)

			assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		})
	}

	for _, ref := range []string{"shop", testProject} {
		t.Run("accepts the request's own project written as "+ref, func(t *testing.T) {
			h := newHarness(t, manifest.DefaultLimits)
			yaml := strings.Replace(topicYAML, "{name: orders}", "{name: orders, project: "+ref+"}", 1)

			resp, err := h.plan(t, yaml)

			require.NoError(t, err)
			assert.Len(t, resp.GetEntries(), 2)
		})
	}

	t.Run("refuses what is over the limits", func(t *testing.T) {
		limits := manifest.DefaultLimits
		limits.MaxResources = 1
		h := newHarness(t, limits)

		_, err := h.plan(t, topicYAML)

		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))

		limits = manifest.DefaultLimits
		limits.MaxManifestBytes = 10
		h = newHarness(t, limits)
		_, err = h.plan(t, topicYAML)
		assert.Error(t, err)
		assert.Empty(t, h.plane.tokens)
	})

	t.Run("refuses an empty or unparsable manifest", func(t *testing.T) {
		h := newHarness(t, manifest.DefaultLimits)
		for _, yaml := range []string{"", "# nothing", "kind: Nope"} {
			_, err := h.plan(t, yaml)
			assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), "%q", yaml)
		}
	})

	t.Run("needs a token to forward", func(t *testing.T) {
		h := newHarness(t, manifest.DefaultLimits)

		_, err := h.client.PlanManifest(callAs(context.Background(), ""), &manifestv1.PlanManifestRequest{ProjectId: testProject, Manifest: topicYAML})

		assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
	})

	t.Run("does not put the token or a backend address in an error", func(t *testing.T) {
		h := newHarness(t, manifest.DefaultLimits)
		token := jwt(10 * time.Minute)
		h.plane.forErr = status.Error(codes.Unavailable, "dial tcp 10.0.0.7:8000: "+token)

		_, err := h.client.PlanManifest(callAs(context.Background(), token), &manifestv1.PlanManifestRequest{ProjectId: testProject, Manifest: topicYAML})

		require.Error(t, err)
		assert.NotContains(t, err.Error(), token)
		assert.NotContains(t, err.Error(), "10.0.0.7")
	})

	t.Run("limits how many run at once", func(t *testing.T) {
		limits := manifest.DefaultLimits
		limits.MaxConcurrent = 1
		h := newHarness(t, limits)
		plan, err := h.plan(t, topicYAML)
		require.NoError(t, err)
		started, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		h.plane.onCreate = func(context.Context) { once.Do(func() { close(started) }); <-release }
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = h.apply(t, userCtx(), topicYAML, plan.GetPlanHash())
		}()
		<-started

		_, err = h.plan(t, topicYAML)
		close(release)
		<-done

		assert.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(err))
	})
}

func TestApplyManifest(t *testing.T) {
	t.Run("applies what was planned, one result at a time, marked console", func(t *testing.T) {
		h := newHarness(t, manifest.DefaultLimits)
		plan, err := h.plan(t, topicYAML)
		require.NoError(t, err)

		msgs, err := h.apply(t, userCtx(), topicYAML, plan.GetPlanHash())

		require.NoError(t, err)
		assert.Equal(t, []string{"create Topic/orders", "create Topic/events"}, h.plane.written())
		assert.Equal(t, []manifestv1.ApplyStatus{manifestv1.ApplyStatus_APPLY_STATUS_CREATED, manifestv1.ApplyStatus_APPLY_STATUS_CREATED}, results(msgs))
		require.NotNil(t, finished(msgs))
		assert.True(t, finished(msgs).GetConverged())
		assert.Equal(t, "console", h.plane.live["Topic/orders"].(*pubsubv1.Topic).GetLabels()[engine.ManagedByLabel])
	})

	t.Run("writes nothing when the state changed since the plan", func(t *testing.T) {
		h := newHarness(t, manifest.DefaultLimits)
		plan, err := h.plan(t, topicYAML)
		require.NoError(t, err)
		h.plane.live["Topic/orders"] = &pubsubv1.Topic{TopicId: "t1", Name: "orders"}

		_, err = h.apply(t, userCtx(), topicYAML, plan.GetPlanHash())

		assert.Equal(t, connect.CodeAborted, connect.CodeOf(err))
		assert.Empty(t, h.plane.written())
	})

	t.Run("needs a plan hash", func(t *testing.T) {
		h := newHarness(t, manifest.DefaultLimits)

		_, err := h.apply(t, userCtx(), topicYAML, "")

		assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		assert.Empty(t, h.plane.written())
	})

	t.Run("refuses before any write while a service is disabled", func(t *testing.T) {
		h := newHarness(t, manifest.DefaultLimits)
		plan, err := h.plan(t, topicYAML)
		require.NoError(t, err)
		h.plane.disabled = []string{"pubsub"}

		_, err = h.apply(t, userCtx(), topicYAML, plan.GetPlanHash())

		assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
		assert.ErrorContains(t, err, "pubsub")
		assert.Empty(t, h.plane.written())
	})

	t.Run("refuses a replacement before any write", func(t *testing.T) {
		h := newHarness(t, manifest.DefaultLimits)
		yaml := topicYAML + `---
apiVersion: minerva.dev/v1
kind: Application
metadata: {name: api, environment: prod}
spec: {kind: APPLICATION_KIND_WEB}
`
		h.plane.live["Application/api"] = &applicationv1.Application{ApplicationId: "a1", Name: "api", Kind: applicationv1.ApplicationKind_APPLICATION_KIND_WORKER}
		plan, err := h.plan(t, yaml)
		require.NoError(t, err)
		require.Equal(t, manifestv1.PlanAction_PLAN_ACTION_REPLACE, plan.GetEntries()[2].GetAction())

		_, err = h.apply(t, userCtx(), yaml, plan.GetPlanHash())

		assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
		assert.Empty(t, h.plane.written())
	})

	t.Run("stops before the next resource when the token is about to expire", func(t *testing.T) {
		h := newHarness(t, manifest.DefaultLimits)
		plan, err := h.plan(t, topicYAML)
		require.NoError(t, err)

		msgs, err := h.apply(t, callAs(context.Background(), jwt(time.Minute)), topicYAML, plan.GetPlanHash())

		require.NoError(t, err)
		assert.Empty(t, h.plane.written())
		assert.Equal(t, []manifestv1.ApplyStatus{manifestv1.ApplyStatus_APPLY_STATUS_SKIPPED, manifestv1.ApplyStatus_APPLY_STATUS_SKIPPED}, results(msgs))
		require.NotNil(t, finished(msgs))
		assert.False(t, finished(msgs).GetConverged())
		assert.Contains(t, finished(msgs).GetMessage(), "plan again")
	})

	t.Run("reports a failed resource without the token and stops", func(t *testing.T) {
		h := newHarness(t, manifest.DefaultLimits)
		plan, err := h.plan(t, topicYAML)
		require.NoError(t, err)
		token := jwt(10 * time.Minute)
		h.plane.createErr = status.Error(codes.PermissionDenied, "no pubsub.topics.create for "+token)

		msgs, err := h.apply(t, callAs(context.Background(), token), topicYAML, plan.GetPlanHash())

		require.NoError(t, err)
		assert.Equal(t, []manifestv1.ApplyStatus{manifestv1.ApplyStatus_APPLY_STATUS_FAILED, manifestv1.ApplyStatus_APPLY_STATUS_SKIPPED}, results(msgs))
		assert.False(t, finished(msgs).GetConverged())
		for _, m := range msgs {
			assert.NotContains(t, m.GetResult().GetMessage(), token)
		}
		assert.Contains(t, msgs[len(msgs)-3].GetResult().GetMessage(), "pubsub.topics.create")
	})

	t.Run("sends a first message at once and heartbeats while it waits", func(t *testing.T) {
		limits := manifest.DefaultLimits
		limits.HeartbeatInterval = 10 * time.Millisecond
		h := newHarness(t, limits)
		plan, err := h.plan(t, topicYAML)
		require.NoError(t, err)
		h.plane.onCreate = func(context.Context) { time.Sleep(60 * time.Millisecond) }

		msgs, err := h.apply(t, userCtx(), topicYAML, plan.GetPlanHash())

		require.NoError(t, err)
		require.NotEmpty(t, msgs)
		assert.NotNil(t, msgs[0].GetHeartbeat())
		beats := 0
		for _, m := range msgs {
			if m.GetHeartbeat() != nil {
				beats++
			}
		}
		assert.Greater(t, beats, 3)
	})

	t.Run("stops writing when the client goes away", func(t *testing.T) {
		h := newHarness(t, manifest.DefaultLimits)
		plan, err := h.plan(t, topicYAML)
		require.NoError(t, err)
		ctx, cancel := context.WithCancel(userCtx())
		cancelled := make(chan struct{})
		var once sync.Once
		h.plane.onCreate = func(serverCtx context.Context) {
			cancel()
			select {
			case <-serverCtx.Done():
			case <-time.After(5 * time.Second):
				t.Error("the apply was not cancelled")
			}
			once.Do(func() { close(cancelled) })
		}
		h.plane.createErr = context.Canceled

		_, _ = h.apply(t, ctx, topicYAML, plan.GetPlanHash())

		select {
		case <-cancelled:
		case <-time.After(5 * time.Second):
			t.Fatal("create was not reached")
		}
	})
}

func TestConcurrencyPerCaller(t *testing.T) {
	// Arrange: one apply of user-1 is stuck in a create.
	limits := manifest.DefaultLimits
	limits.MaxConcurrentPerCaller = 1
	h := newHarness(t, limits)
	entered, unblock := make(chan struct{}), make(chan struct{})
	var once sync.Once
	h.plane.onCreate = func(context.Context) {
		once.Do(func() { close(entered) })
		<-unblock
	}
	planned, err := h.plan(t, topicYAML)
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() {
		_, err := h.apply(t, userCtx(), topicYAML, planned.GetPlanHash())
		done <- err
	}()
	<-entered

	// Act
	_, same := h.plan(t, topicYAML)
	other := callAsPrincipal(context.Background(), "user-2", jwt(10*time.Minute))
	_, otherErr := h.client.PlanManifest(other, &manifestv1.PlanManifestRequest{ProjectId: testProject, Manifest: topicYAML})
	close(unblock)

	// Assert
	assert.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(same))
	assert.NoError(t, otherErr)
	require.NoError(t, <-done)
	_, after := h.plan(t, topicYAML)
	assert.NoError(t, after, "the slot is given back")
}

func TestPlanManifest_TimesOut(t *testing.T) {
	limits := manifest.DefaultLimits
	limits.PlanTimeout = 50 * time.Millisecond
	h := newHarness(t, limits)
	h.plane.blockFind = true

	_, err := h.plan(t, topicYAML)

	assert.Equal(t, connect.CodeDeadlineExceeded, connect.CodeOf(err))
}

func TestEnvironmentOverride(t *testing.T) {
	const two = `apiVersion: minerva.dev/v1
kind: Config
metadata: {name: c, environment: staging}
spec: {data: {A: b}}
---
apiVersion: minerva.dev/v1
kind: Config
metadata: {name: c, environment: prod}
spec: {data: {A: b}}
`
	h := newHarness(t, manifest.DefaultLimits)

	_, err := h.client.PlanManifest(userCtx(), &manifestv1.PlanManifestRequest{ProjectId: testProject, Environment: "prod", Manifest: two})

	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	assert.ErrorContains(t, err, "duplicate")
}

func TestPlanManifest_RefusesAResourceBeingDeleted(t *testing.T) {
	h := newHarness(t, manifest.DefaultLimits)
	h.plane.live["Topic/orders"] = &pubsubv1.Topic{TopicId: "t-orders", Name: "orders", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_DELETING}}

	_, err := h.plan(t, topicYAML)

	assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	assert.ErrorContains(t, err, "is being deleted")
}

// auditSpy keeps what was recorded.
type auditSpy struct {
	mu     sync.Mutex
	events []auditlog.Event
}

func (a *auditSpy) Record(_ context.Context, e auditlog.Event) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, e)
}

// actions lists the successful operations.
func (a *auditSpy) actions() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, e := range a.events {
		if e.Outcome == auditlog.OutcomeSuccess {
			out = append(out, e.Action)
		}
	}
	return out
}
