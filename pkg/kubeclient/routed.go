package kubeclient

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
)

var (
	// ErrNoClusterInContext means a Routed client was used with a context that
	// names no workload cluster while several are configured. It fails closed:
	// guessing a cluster would write one Project's objects into another's.
	ErrNoClusterInContext = errors.New("kubeclient: no workload cluster chosen for this request")

	// ErrScopeNotFound is what a ClusterLookup returns when the Environment it
	// was asked about does not exist in the Project. The Routed client reports
	// it as a Kubernetes NotFound, the same answer a missing object gives, so a
	// caller cannot tell a missing Environment from a missing Application.
	ErrScopeNotFound = errors.New("kubeclient: environment not found in project")
)

// ClusterLookup resolves the workload cluster of the request a context belongs
// to. It runs at most once per context, on the first client call.
type ClusterLookup func(ctx context.Context) (clusterID string, err error)

type clusterSourceKey struct{}

// clusterSource memoises one request's cluster resolution. A failure caused by
// the calling context ending is not memoised: it says nothing about the
// Environment, and would otherwise fail every later call of the request.
type clusterSource struct {
	lookup ClusterLookup

	mu   sync.Mutex
	done bool
	id   string
	err  error
}

func (s *clusterSource) resolve(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return s.id, s.err
	}
	id, err := s.lookup(ctx)
	if err != nil && ctx.Err() != nil {
		return "", err
	}
	s.done, s.id, s.err = true, id, err
	return id, err
}

// WithCluster returns a context whose Routed client calls go to clusterID.
func WithCluster(ctx context.Context, clusterID string) context.Context {
	return WithClusterLookup(ctx, func(context.Context) (string, error) { return clusterID, nil })
}

// WithClusterLookup returns a context whose Routed client calls go to the
// cluster lookup resolves, on first use. Resolving lazily keeps the lookup
// (a Project Service call) behind the handler's authorization check.
func WithClusterLookup(ctx context.Context, lookup ClusterLookup) context.Context {
	return context.WithValue(ctx, clusterSourceKey{}, &clusterSource{lookup: lookup})
}

// ClusterFromContext returns the cluster the context was routed to, or
// ErrNoClusterInContext when it names none.
func ClusterFromContext(ctx context.Context) (string, error) {
	src, ok := ctx.Value(clusterSourceKey{}).(*clusterSource)
	if !ok {
		return "", ErrNoClusterInContext
	}
	return src.resolve(ctx)
}

// clientSource is the part of Registry a Routed client needs.
type clientSource interface {
	Client(clusterID string) (client.Client, error)
	ClusterIDs() []string
}

// Routed is a client.Client that sends each call to the workload cluster the
// call's context names (WithCluster / WithClusterLookup), so a service written
// against a single client.Client serves every cluster of ADR-0097 unchanged.
// With exactly one cluster configured, a context naming none uses that one
// (the single-cluster setup where Platform and workloads share a cluster).
type Routed struct {
	clusters clientSource
}

var _ client.Client = (*Routed)(nil)

// NewRouted wraps the clusters of a Registry.
func NewRouted(clusters clientSource) *Routed {
	return &Routed{clusters: clusters}
}

func (r *Routed) pick(ctx context.Context) (client.Client, error) {
	id, err := ClusterFromContext(ctx)
	switch {
	case errors.Is(err, ErrNoClusterInContext):
		ids := r.clusters.ClusterIDs()
		if len(ids) != 1 {
			return nil, err
		}
		id = ids[0]
	case errors.Is(err, ErrScopeNotFound):
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "environments"}, "")
	case err != nil:
		return nil, fmt.Errorf("kubeclient: resolve workload cluster: %w", err)
	}
	return r.clusters.Client(id)
}

func (r *Routed) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	c, err := r.pick(ctx)
	if err != nil {
		return err
	}
	return c.Get(ctx, key, obj, opts...)
}

func (r *Routed) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	c, err := r.pick(ctx)
	if err != nil {
		return err
	}
	return c.List(ctx, list, opts...)
}

func (r *Routed) Create(ctx context.Context, obj client.Object, opts ...client.CreateOption) error {
	c, err := r.pick(ctx)
	if err != nil {
		return err
	}
	return c.Create(ctx, obj, opts...)
}

func (r *Routed) Delete(ctx context.Context, obj client.Object, opts ...client.DeleteOption) error {
	c, err := r.pick(ctx)
	if err != nil {
		return err
	}
	return c.Delete(ctx, obj, opts...)
}

func (r *Routed) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	c, err := r.pick(ctx)
	if err != nil {
		return err
	}
	return c.Update(ctx, obj, opts...)
}

func (r *Routed) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
	c, err := r.pick(ctx)
	if err != nil {
		return err
	}
	return c.Patch(ctx, obj, patch, opts...)
}

func (r *Routed) Apply(ctx context.Context, obj runtime.ApplyConfiguration, opts ...client.ApplyOption) error {
	c, err := r.pick(ctx)
	if err != nil {
		return err
	}
	return c.Apply(ctx, obj, opts...)
}

func (r *Routed) DeleteAllOf(ctx context.Context, obj client.Object, opts ...client.DeleteAllOfOption) error {
	c, err := r.pick(ctx)
	if err != nil {
		return err
	}
	return c.DeleteAllOf(ctx, obj, opts...)
}

func (r *Routed) Status() client.SubResourceWriter { return routedSubResource{r: r, name: "status"} }

func (r *Routed) SubResource(name string) client.SubResourceClient {
	return routedSubResource{r: r, name: name}
}

// Scheme is the same for every cluster, so it does not depend on a context.
func (r *Routed) Scheme() *runtime.Scheme {
	scheme, err := NewScheme()
	if err != nil {
		return nil
	}
	return scheme
}

// RESTMapper has no context to route by; it is served by the first cluster
// (in ID order) that can be reached, and nil when none can.
func (r *Routed) RESTMapper() meta.RESTMapper {
	ids := r.clusters.ClusterIDs()
	sort.Strings(ids)
	for _, id := range ids {
		if c, err := r.clusters.Client(id); err == nil {
			return c.RESTMapper()
		}
	}
	return nil
}

func (r *Routed) GroupVersionKindFor(obj runtime.Object) (schema.GroupVersionKind, error) {
	scheme := r.Scheme()
	if scheme == nil {
		return schema.GroupVersionKind{}, errors.New("kubeclient: scheme unavailable")
	}
	return apiutil.GVKForObject(obj, scheme)
}

func (r *Routed) IsObjectNamespaced(runtime.Object) (bool, error) {
	return false, errors.New("kubeclient: IsObjectNamespaced is not supported by a routed client")
}

// routedSubResource routes a subresource call (status, ...) like Routed does.
type routedSubResource struct {
	r    *Routed
	name string
}

var _ client.SubResourceClient = routedSubResource{}

func (s routedSubResource) Get(ctx context.Context, obj client.Object, subResource client.Object, opts ...client.SubResourceGetOption) error {
	c, err := s.r.pick(ctx)
	if err != nil {
		return err
	}
	return c.SubResource(s.name).Get(ctx, obj, subResource, opts...)
}

func (s routedSubResource) Create(ctx context.Context, obj client.Object, subResource client.Object, opts ...client.SubResourceCreateOption) error {
	c, err := s.r.pick(ctx)
	if err != nil {
		return err
	}
	return c.SubResource(s.name).Create(ctx, obj, subResource, opts...)
}

func (s routedSubResource) Update(ctx context.Context, obj client.Object, opts ...client.SubResourceUpdateOption) error {
	c, err := s.r.pick(ctx)
	if err != nil {
		return err
	}
	return c.SubResource(s.name).Update(ctx, obj, opts...)
}

func (s routedSubResource) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.SubResourcePatchOption) error {
	c, err := s.r.pick(ctx)
	if err != nil {
		return err
	}
	return c.SubResource(s.name).Patch(ctx, obj, patch, opts...)
}

func (s routedSubResource) Apply(ctx context.Context, obj runtime.ApplyConfiguration, opts ...client.SubResourceApplyOption) error {
	c, err := s.r.pick(ctx)
	if err != nil {
		return err
	}
	return c.SubResource(s.name).Apply(ctx, obj, opts...)
}
