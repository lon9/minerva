package kubeclient

import (
	"context"
	"reflect"
	"testing"

	"connectrpc.com/connect/v2"
)

type environmentScoped struct{ project, environment string }

func (m *environmentScoped) GetProjectId() string     { return m.project }
func (m *environmentScoped) GetEnvironmentId() string { return m.environment }

type projectScoped struct{}

func (*projectScoped) GetProjectId() string { return "p1" }

type unscoped struct{}

// messageStream is the server side of a unary call that delivers msg to the
// handler on Receive, standing in for a transport.
type messageStream struct {
	msg any
}

func (s messageStream) Receive(dst any) error {
	reflect.ValueOf(dst).Elem().Set(reflect.ValueOf(s.msg).Elem())
	return nil
}

func (messageStream) SendHeaders() error { return nil }
func (messageStream) Send(any) error     { return nil }

// resolveThroughInterceptor sends msg through the interceptor and reports the
// cluster the downstream handler's context resolves to once it has received the
// request.
func resolveThroughInterceptor[T any](t *testing.T, msg *T, lookup EnvironmentClusterLookup) (string, error) {
	t.Helper()
	var (
		clusterID string
		err       error
	)
	next := func(ctx context.Context, _ connect.Spec, stream connect.ServerStream) error {
		if recvErr := stream.Receive(new(T)); recvErr != nil {
			return recvErr
		}
		clusterID, err = ClusterFromContext(ctx)
		return nil
	}
	spec := connect.Spec{Procedure: "/test.v1.Svc/Op", StreamType: connect.StreamTypeUnary}
	if runErr := NewClusterInterceptor(lookup)(next)(context.Background(), spec, messageStream{msg: msg}); runErr != nil {
		t.Fatalf("interceptor: %v", runErr)
	}
	return clusterID, err
}

func TestClusterInterceptorAttachesALazyLookupForEnvironmentScopedRequests(t *testing.T) {
	calls := 0
	lookup := func(_ context.Context, projectID, environmentID string) (string, error) {
		calls++
		if projectID != "p1" || environmentID != "e1" {
			t.Errorf("lookup(%q, %q), want p1, e1", projectID, environmentID)
		}
		return "c3", nil
	}

	clusterID, err := resolveThroughInterceptor(t, &environmentScoped{"p1", "e1"}, lookup)

	if err != nil || clusterID != "c3" {
		t.Fatalf("cluster = %q, err = %v; want c3", clusterID, err)
	}
	if calls != 1 {
		t.Errorf("lookup calls = %d, want 1", calls)
	}
}

func TestClusterInterceptorLeavesRequestsWithoutAFullScopeAlone(t *testing.T) {
	lookup := func(context.Context, string, string) (string, error) {
		t.Error("lookup ran for a request that is not environment scoped")
		return "", nil
	}

	cases := map[string]func() (string, error){
		"project only":        func() (string, error) { return resolveThroughInterceptor(t, &projectScoped{}, lookup) },
		"missing environment": func() (string, error) { return resolveThroughInterceptor(t, &environmentScoped{"p1", ""}, lookup) },
		"missing project":     func() (string, error) { return resolveThroughInterceptor(t, &environmentScoped{"", "e1"}, lookup) },
		"unrelated message":   func() (string, error) { return resolveThroughInterceptor(t, &unscoped{}, lookup) },
	}
	for name, run := range cases {
		if _, err := run(); err == nil {
			t.Errorf("%s: a cluster was attached", name)
		}
	}
}
