package manifest

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

// fakeCluster is a stateful Finder and Executor. A created Topic or
// Subscription reports PENDING for pendingFinds lookups before it is ACTIVE.
type fakeCluster struct {
	live         map[string]proto.Message
	calls        []string
	requests     []proto.Message
	pendingFinds int
	remaining    map[string]int
	updateErrs   []error
	createErrs   []error
	denyCreate   string // name of a Topic whose Create is denied
}

func newCluster(live map[string]proto.Message) *fakeCluster {
	if live == nil {
		live = map[string]proto.Message{}
	}
	return &fakeCluster{live: live, remaining: map[string]int{}}
}

func key(kind Kind, name string) string { return string(kind) + "/" + name }

func (c *fakeCluster) Find(_ context.Context, res Resolved, _ map[string]string) (proto.Message, error) {
	if res.EnvironmentPending {
		return nil, nil
	}
	k := key(res.Kind, res.Metadata.Name)
	got, ok := c.live[k]
	if !ok {
		return nil, nil
	}
	if c.remaining[k] > 0 {
		c.remaining[k]--
		switch m := proto.Clone(got).(type) {
		case *pubsubv1.Topic:
			m.Status = &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Pending"}
			return m, nil
		case *pubsubv1.Subscription:
			m.Status = &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Pending"}
			return m, nil
		}
	}
	return got, nil
}

func (c *fakeCluster) Create(_ context.Context, req proto.Message) error {
	if len(c.createErrs) > 0 {
		err := c.createErrs[0]
		c.createErrs = c.createErrs[1:]
		return err
	}
	active := &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Active"}
	var k string
	switch r := req.(type) {
	case *pubsubv1.CreateTopicRequest:
		if r.Name == c.denyCreate {
			return status.Error(codes.PermissionDenied, "denied")
		}
		k = key(KindTopic, r.Name)
		c.live[k] = &pubsubv1.Topic{TopicId: "t-new", Name: r.Name, Status: active}
	case *pubsubv1.CreateSubscriptionRequest:
		k = key(KindSubscription, r.Name)
		c.live[k] = &pubsubv1.Subscription{SubscriptionId: "s-new", Name: r.Name, TopicId: r.TopicId, Status: active}
	case *projectv1.CreateEnvironmentRequest:
		k = key(KindEnvironment, r.Name)
		c.live[k] = &projectv1.Environment{EnvironmentId: "e-new", Name: r.Name}
	case *applicationv1.CreateApplicationRequest:
		k = key(KindApplication, r.Name)
		c.live[k] = &applicationv1.Application{ApplicationId: "a-new", Name: r.Name}
	case *kvv1.CreateKVStoreRequest:
		k = key(KindKV, r.Name)
		c.live[k] = &kvv1.KVStore{KvStoreId: "kv-new", Name: r.Name}
	case *applicationv1.CreateVolumeRequest:
		k = key(KindVolume, r.Name)
		c.live[k] = &applicationv1.Volume{VolumeId: "vol-new", Name: r.Name}
	case *applicationv1.CreateJobRequest:
		k = key(KindJob, r.Name)
		c.live[k] = &applicationv1.Job{JobId: "job-new", Name: r.Name}
	case *databasev1.CreateDatabaseRequest:
		k = key(KindDatabase, r.Name)
		c.live[k] = &databasev1.Database{DatabaseId: "db-new", Name: r.Name}
	case *configv1.CreateConfigRevisionRequest:
		k = key(KindConfig, r.ConfigName)
		next := int32(1)
		if prev, ok := c.live[k].(*configv1.ConfigRevision); ok {
			next = prev.Revision + 1
		}
		c.live[k] = &configv1.ConfigRevision{Name: fmt.Sprintf("%s-%d", r.ConfigName, next), ConfigName: r.ConfigName,
			Revision: next, Data: r.Data, SecretRefs: r.SecretRefs, DatabaseRefs: r.DatabaseRefs, KvRefs: r.KvRefs}
	default:
		return errors.New("fake: unsupported create")
	}
	c.remaining[k] = c.pendingFinds
	c.calls = append(c.calls, "create "+k)
	c.requests = append(c.requests, req)
	return nil
}

func (c *fakeCluster) Update(_ context.Context, req proto.Message) error {
	if len(c.updateErrs) > 0 {
		err := c.updateErrs[0]
		c.updateErrs = c.updateErrs[1:]
		return err
	}
	c.calls = append(c.calls, "update")
	c.requests = append(c.requests, req)
	return nil
}

func (c *fakeCluster) Delete(_ context.Context, res Resolved, _ proto.Message) error {
	k := key(res.Kind, res.Metadata.Name)
	delete(c.live, k)
	c.calls = append(c.calls, "delete "+k)
	return nil
}

var fastOpts = ApplyOptions{WaitTimeout: 50 * time.Millisecond, PollInterval: time.Millisecond}

func topicAndSub() []Resolved {
	return []Resolved{
		resolved(KindTopic, "orders", &pubsubv1.CreateTopicRequest{RetentionSeconds: 3600}, nil),
		resolved(KindSubscription, "billing", &pubsubv1.CreateSubscriptionRequest{MaxDeliver: 5}, map[string]string{"topic": "orders"}),
	}
}

func statuses(r Result) []Status {
	out := make([]Status, len(r.Outcomes))
	for i, o := range r.Outcomes {
		out[i] = o.Status
	}
	return out
}

func activeTopic() *pubsubv1.Topic {
	return &pubsubv1.Topic{TopicId: "t1", Name: "orders", RetentionSeconds: 3600,
		Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Active"}}
}

func TestApply(t *testing.T) {
	ctx := context.Background()

	t.Run("creates the topic and waits for it to be active before the subscription", func(t *testing.T) {
		// Arrange
		c := newCluster(nil)
		c.pendingFinds = 3

		// Act
		res, err := Apply(ctx, c, c, topicAndSub(), fastOpts)

		// Assert
		require.NoError(t, err)
		assert.Equal(t, []Status{StatusCreated, StatusCreated}, statuses(res))
		assert.Equal(t, []string{"create Topic/orders", "create Subscription/billing"}, c.calls)
		sub := c.requests[1].(*pubsubv1.CreateSubscriptionRequest)
		assert.Equal(t, "t-new", sub.TopicId)
	})

	t.Run("reports pending and stops when the dependency never becomes active", func(t *testing.T) {
		c := newCluster(nil)
		c.pendingFinds = 1 << 20

		res, err := Apply(ctx, c, c, topicAndSub(), fastOpts)

		require.NoError(t, err, "pending is not a failure; a rerun converges")
		assert.Equal(t, []Status{StatusCreated, StatusPending}, statuses(res))
		assert.Equal(t, []string{"create Topic/orders"}, c.calls)
	})

	t.Run("a rerun after pending creates only what is missing", func(t *testing.T) {
		c := newCluster(map[string]proto.Message{"Topic/orders": activeTopic()})

		res, err := Apply(ctx, c, c, topicAndSub(), fastOpts)

		require.NoError(t, err)
		assert.Equal(t, []Status{StatusUnchanged, StatusCreated}, statuses(res))
		assert.Equal(t, []string{"create Subscription/billing"}, c.calls)
	})

	t.Run("makes no call when everything matches", func(t *testing.T) {
		c := newCluster(map[string]proto.Message{
			"Topic/orders": activeTopic(),
			"Subscription/billing": &pubsubv1.Subscription{SubscriptionId: "s1", Name: "billing", MaxDeliver: 5, TopicId: "t1",
				Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Active"}},
		})

		res, err := Apply(ctx, c, c, topicAndSub(), fastOpts)

		require.NoError(t, err)
		assert.Equal(t, []Status{StatusUnchanged, StatusUnchanged}, statuses(res))
		assert.Empty(t, c.calls)
	})

	t.Run("uses the id of an environment created in the same run", func(t *testing.T) {
		c := newCluster(nil)
		env := resolved(KindEnvironment, "prod", &projectv1.CreateEnvironmentRequest{}, nil)
		app := envScoped(resolved(KindApplication, "web", &applicationv1.CreateApplicationRequest{DisplayName: "Web"}, nil))
		app.EnvironmentID = ""
		app.EnvironmentPending = true

		res, err := Apply(ctx, c, c, []Resolved{env, app}, fastOpts)

		require.NoError(t, err)
		assert.Equal(t, []Status{StatusCreated, StatusCreated}, statuses(res))
		assert.Equal(t, "e-new", c.requests[1].(*applicationv1.CreateApplicationRequest).EnvironmentId)
	})

	t.Run("retries an update that lost an etag race", func(t *testing.T) {
		c := newCluster(map[string]proto.Message{
			"Application/web": &applicationv1.Application{ApplicationId: "a1", Name: "web", DisplayName: "Old"},
		})
		c.updateErrs = []error{status.Error(codes.Aborted, "etag mismatch")}
		app := envScoped(resolved(KindApplication, "web", &applicationv1.CreateApplicationRequest{DisplayName: "Web"}, nil))

		res, err := Apply(ctx, c, c, []Resolved{app}, fastOpts)

		require.NoError(t, err)
		assert.Equal(t, []Status{StatusUpdated}, statuses(res))
		assert.Equal(t, []string{"update"}, c.calls)
	})

	t.Run("waits for a new environment namespace that is not ready yet", func(t *testing.T) {
		c := newCluster(nil)
		notReady := status.Error(codes.Unavailable, "environment namespace is not ready: NamespaceMissing")
		c.createErrs = []error{notReady, notReady}
		app := envScoped(resolved(KindApplication, "web", &applicationv1.CreateApplicationRequest{DisplayName: "Web"}, nil))

		res, err := Apply(ctx, c, c, []Resolved{app}, fastOpts)

		require.NoError(t, err)
		assert.Equal(t, []Status{StatusCreated}, statuses(res))
	})

	t.Run("fails on an unavailable that is not a namespace wait", func(t *testing.T) {
		c := newCluster(nil)
		c.createErrs = []error{status.Error(codes.Unavailable, "connection refused")}
		app := envScoped(resolved(KindApplication, "web", &applicationv1.CreateApplicationRequest{DisplayName: "Web"}, nil))

		res, err := Apply(ctx, c, c, []Resolved{app}, fastOpts)

		require.Error(t, err)
		assert.Equal(t, []Status{StatusFailed}, statuses(res))
	})

	t.Run("re-plans a create that lost a name race", func(t *testing.T) {
		// Arrange: the first lookup sees nothing, then a competitor creates
		// the same application and our create is rejected.
		c := newCluster(nil)
		c.createErrs = []error{status.Error(codes.AlreadyExists, "taken")}
		// Finds 1 (plan) and 2 (apply) see nothing; the retry's find sees it.
		f := &lateFinder{fakeCluster: c, appearAfter: 2, appears: map[string]proto.Message{
			"Application/web": &applicationv1.Application{ApplicationId: "a9", Name: "web", DisplayName: "Web"},
		}}
		app := envScoped(resolved(KindApplication, "web", &applicationv1.CreateApplicationRequest{DisplayName: "Web"}, nil))
		opts := fastOpts

		// Act
		res, err := Apply(ctx, f, c, []Resolved{app}, opts)

		// Assert
		require.NoError(t, err)
		assert.Equal(t, []Status{StatusUnchanged}, statuses(res))
		assert.Empty(t, c.calls)
	})

	t.Run("refuses a replacement without permission before changing anything", func(t *testing.T) {
		c := newCluster(map[string]proto.Message{
			"Application/web": &applicationv1.Application{ApplicationId: "a1", Name: "web",
				Kind: applicationv1.ApplicationKind_APPLICATION_KIND_WORKER},
		})
		replace := envScoped(resolved(KindApplication, "web",
			&applicationv1.CreateApplicationRequest{Kind: applicationv1.ApplicationKind_APPLICATION_KIND_WEB}, nil))
		create := resolved(KindTopic, "orders", &pubsubv1.CreateTopicRequest{}, nil)

		res, err := Apply(ctx, c, c, []Resolved{create, replace}, fastOpts)

		var refused *ReplaceNotAllowedError
		require.ErrorAs(t, err, &refused)
		assert.Equal(t, []string{"Application web"}, refused.Resources)
		assert.Empty(t, res.Outcomes)
		assert.Empty(t, c.calls)
	})

	t.Run("replaces by deleting and recreating when allowed", func(t *testing.T) {
		c := newCluster(map[string]proto.Message{
			"Application/web": &applicationv1.Application{ApplicationId: "a1", Name: "web",
				Kind: applicationv1.ApplicationKind_APPLICATION_KIND_WORKER},
		})
		replace := envScoped(resolved(KindApplication, "web",
			&applicationv1.CreateApplicationRequest{Kind: applicationv1.ApplicationKind_APPLICATION_KIND_WEB}, nil))
		opts := fastOpts
		opts.AllowReplace = true

		res, err := Apply(ctx, c, c, []Resolved{replace}, opts)

		require.NoError(t, err)
		assert.Equal(t, []Status{StatusReplaced}, statuses(res))
		assert.Equal(t, []string{"delete Application/web", "create Application/web"}, c.calls)
	})

	t.Run("stops at the first failure, skips the rest and rolls nothing back", func(t *testing.T) {
		c := newCluster(nil)
		c.denyCreate = "b"
		rs := []Resolved{
			resolved(KindTopic, "a", &pubsubv1.CreateTopicRequest{}, nil),
			resolved(KindTopic, "b", &pubsubv1.CreateTopicRequest{}, nil),
			resolved(KindTopic, "c", &pubsubv1.CreateTopicRequest{}, nil),
		}

		res, err := Apply(ctx, c, c, rs, fastOpts)

		require.Error(t, err)
		assert.Equal(t, []Status{StatusCreated, StatusFailed, StatusSkipped}, statuses(res))
		assert.Equal(t, codes.PermissionDenied, status.Code(res.Outcomes[1].Err))
		assert.Equal(t, []string{"create Topic/a"}, c.calls, "nothing is deleted after the failure")
	})
}

// lateFinder makes the resources in appears visible only from the
// appearAfter-th Find of that key onwards, as if a competitor created them.
type lateFinder struct {
	*fakeCluster
	appearAfter int
	appears     map[string]proto.Message
	finds       map[string]int
}

func (l *lateFinder) Find(ctx context.Context, res Resolved, ids map[string]string) (proto.Message, error) {
	if l.finds == nil {
		l.finds = map[string]int{}
	}
	k := key(res.Kind, res.Metadata.Name)
	l.finds[k]++
	if m, ok := l.appears[k]; ok && l.finds[k] > l.appearAfter {
		return m, nil
	}
	return l.fakeCluster.Find(ctx, res, ids)
}

func configResolved(version int32) Resolved {
	return envScoped(resolved(KindConfig, "app", &configv1.CreateConfigRevisionRequest{
		Data:       map[string]string{"MODE": "prod"},
		SecretRefs: []*configv1.SecretRef{{Name: "API_KEY", Secret: "api-key", Version: version}},
	}, nil))
}

func liveConfig(version int32) *configv1.ConfigRevision {
	return &configv1.ConfigRevision{
		Name: "app-1", Revision: 1, Data: map[string]string{"MODE": "prod"},
		SecretRefs: []*configv1.SecretRef{{Name: "API_KEY", Secret: "api-key", Version: version}},
	}
}

func TestApply_ConfigReferencingTheSameSecretVersionsIsUnchanged(t *testing.T) {
	// Arrange
	c := newCluster(map[string]proto.Message{key(KindConfig, "app"): liveConfig(1)})

	// Act
	res, err := Apply(context.Background(), c, c, []Resolved{configResolved(1)}, fastOpts)

	// Assert
	require.NoError(t, err)
	assert.Equal(t, StatusUnchanged, res.Outcomes[0].Status)
	assert.Empty(t, c.calls)
}

func TestApply_ConfigReferencingANewSecretVersionCreatesARevision(t *testing.T) {
	// Arrange
	c := newCluster(map[string]proto.Message{key(KindConfig, "app"): liveConfig(1)})

	// Act
	res, err := Apply(context.Background(), c, c, []Resolved{configResolved(2)}, fastOpts)

	// Assert
	require.NoError(t, err)
	assert.Equal(t, StatusUpdated, res.Outcomes[0].Status)
	req := c.requests[0].(*configv1.CreateConfigRevisionRequest)
	assert.Equal(t, int32(2), req.SecretRefs[0].Version)
	assert.Equal(t, "app", req.ConfigName)
}

// lingeringCluster makes a deleted resource stay visible to Find for lingerFinds
// lookups, as for kinds whose Delete returns before the object is gone.
type lingeringCluster struct {
	*fakeCluster
	lingerFinds int
	lingering   map[string]proto.Message
}

func (l *lingeringCluster) Delete(ctx context.Context, res Resolved, live proto.Message) error {
	if l.lingering == nil {
		l.lingering = map[string]proto.Message{}
	}
	l.lingering[key(res.Kind, res.Metadata.Name)] = live
	return l.fakeCluster.Delete(ctx, res, live)
}

func (l *lingeringCluster) Find(ctx context.Context, res Resolved, ids map[string]string) (proto.Message, error) {
	k := key(res.Kind, res.Metadata.Name)
	if m, ok := l.lingering[k]; ok && l.lingerFinds > 0 {
		l.lingerFinds--
		return m, nil
	}
	return l.fakeCluster.Find(ctx, res, ids)
}

func replaceAppFixture() (*lingeringCluster, Resolved, ApplyOptions) {
	c := &lingeringCluster{fakeCluster: newCluster(map[string]proto.Message{
		"Application/web": &applicationv1.Application{ApplicationId: "a1", Name: "web",
			Kind: applicationv1.ApplicationKind_APPLICATION_KIND_WORKER},
	})}
	replace := envScoped(resolved(KindApplication, "web",
		&applicationv1.CreateApplicationRequest{Kind: applicationv1.ApplicationKind_APPLICATION_KIND_WEB}, nil))
	opts := fastOpts
	opts.AllowReplace = true
	return c, replace, opts
}

func TestApply_ReplaceWaitsForAsyncDeleteBeforeRecreating(t *testing.T) {
	// Arrange: the old Application stays visible for 3 lookups after Delete.
	c, replace, opts := replaceAppFixture()
	c.lingerFinds = 3

	// Act
	res, err := Apply(context.Background(), c, c, []Resolved{replace}, opts)

	// Assert
	require.NoError(t, err)
	assert.Equal(t, []Status{StatusReplaced}, statuses(res))
	assert.Equal(t, []string{"delete Application/web", "create Application/web"}, c.calls)
}

func TestApply_ReplaceFailsWhenDeletedResourceNeverDisappears(t *testing.T) {
	c, replace, opts := replaceAppFixture()
	c.lingerFinds = 1 << 30

	res, err := Apply(context.Background(), c, c, []Resolved{replace}, opts)

	require.Error(t, err)
	assert.Equal(t, []Status{StatusFailed}, statuses(res))
	assert.Contains(t, res.Outcomes[0].Err.Error(), "still exists after delete")
	assert.Equal(t, []string{"delete Application/web"}, c.calls, "no create while the old one lingers")
}
