// Package config implements ConfigService: creating and reading immutable
// ConfigRevision CRDs and storing the values their secretRefs resolve to in a SecretStore. There
// is no database; the CRD in the environment's Namespace is the source of truth
// (docs/design/application-execution-design.md 3.5節, ADR-0078, ADR-0082).
package config

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/pagetoken"
)

const (
	defaultPageSize = 50
	maxPageSize     = 200
)

// Service implements the Config operations.
type Service struct {
	client  client.Client
	envs    *envensure.Ensurer
	secrets SecretStore
	// accessor is nil when no Secret Service is configured.
	accessor SecretAccessor
}

// Option configures optional Service collaborators.
type Option func(*Service)

// WithSecretAccessor makes secretRefs resolvable. Without it they are refused.
func WithSecretAccessor(a SecretAccessor) Option {
	return func(s *Service) { s.accessor = a }
}

// NewService wires a Service over a Kubernetes client, Project Service's
// environment directory and a SecretStore.
func NewService(c client.Client, envs envensure.Directory, secrets SecretStore, opts ...Option) *Service {
	s := &Service{client: c, envs: envensure.New(c, envs), secrets: secrets}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// CreateInput is the input of CreateConfigRevision.
type CreateInput struct {
	ProjectID     string
	EnvironmentID string
	ConfigName    string
	// Data are non-secret values, stored in the CRD.
	Data map[string]string
	// SecretRefs expose Secret Service secrets of the same Project.
	SecretRefs []paasv1beta1.SecretRef
	// Authorization is the caller's own Authorization header, forwarded to read SecretRefs.
	Authorization string
	// DatabaseRefs expose credentials of Databases in the same Environment by reference.
	DatabaseRefs []paasv1beta1.DatabaseRef
	// KVRefs expose connection values of KVStores in the same Environment by reference.
	KVRefs []paasv1beta1.KVRef
}

// CreateConfigRevision creates the next revision of a config. It returns
// *envensure.NamespaceNotReadyError (retryable) until the Orchestrator has
// created the Namespace, and ErrConflict (retryable) when another writer took
// the revision number first.
func (s *Service) CreateConfigRevision(ctx context.Context, in CreateInput) (*paasv1beta1.ConfigRevision, error) {
	if err := validateScope(in.ProjectID, in.EnvironmentID); err != nil {
		return nil, err
	}
	if err := validateConfigName(in.ConfigName); err != nil {
		return nil, err
	}
	if err := validateEntries(in.Data, in.SecretRefs, in.DatabaseRefs, in.KVRefs); err != nil {
		return nil, err
	}
	if err := s.envs.Ensure(ctx, in.ProjectID, in.EnvironmentID); err != nil {
		return nil, err
	}
	namespace := paasv1beta1.NamespaceName(in.EnvironmentID)
	if err := s.requireDatabases(ctx, namespace, in.DatabaseRefs); err != nil {
		return nil, err
	}
	if err := s.requireKVStores(ctx, namespace, in.KVRefs); err != nil {
		return nil, err
	}
	// Every ref is read before anything is written, so one failure creates nothing.
	values, err := s.resolveSecretRefs(ctx, in)
	if err != nil {
		return nil, err
	}
	revision, err := s.nextRevision(ctx, namespace, in.ConfigName)
	if err != nil {
		return nil, err
	}
	rev := &paasv1beta1.ConfigRevision{
		Name:      paasv1beta1.ConfigRevisionName(in.ConfigName, revision),
		Namespace: namespace,
		Labels: map[string]string{
			paasv1beta1.LabelProjectID:     in.ProjectID,
			paasv1beta1.LabelEnvironmentID: in.EnvironmentID,
			paasv1beta1.LabelConfigName:    in.ConfigName,
		},
		Spec: paasv1beta1.ConfigRevisionSpec{ConfigName: in.ConfigName, Revision: revision, Data: in.Data, SecretRefs: sortedSecretRefs(in.SecretRefs), DatabaseRefs: sortedRefs(in.DatabaseRefs), KVRefs: sortedKVRefs(in.KVRefs)},
	}
	// The Secret is written first: a revision must never point at a Secret that
	// does not exist yet, because a Release may pin it the moment it is visible.
	if len(values) > 0 {
		ref := SecretRef{Namespace: namespace, Name: paasv1beta1.ConfigSecretName(in.ConfigName, revision)}
		if err := s.putSecret(ctx, ref, rev.Name, values); err != nil {
			return nil, err
		}
		rev.Spec.SecretName = ref.Name
	}
	if err := s.client.Create(ctx, rev); err != nil {
		s.discardSecret(ctx, namespace, rev.Spec.SecretName)
		if apierrors.IsAlreadyExists(err) {
			return nil, ErrConflict
		}
		return nil, fmt.Errorf("config: create config revision: %w", err)
	}
	return rev, nil
}

// orphanSecretGrace is how old a Secret without a ConfigRevision must be before a retry may
// take its name. CreateConfigRevision writes the Secret before the CRD, so a younger one may
// belong to a Create that is still in flight.
const orphanSecretGrace = 2 * time.Minute

// putSecret stores the revision's Secret. A name that is taken is normally a conflict, except
// for an orphan left by a Create that stopped between the Secret and the CRD (REL-022): with
// no ConfigRevision of that name and an age past orphanSecretGrace nobody has seen it, so it
// is replaced instead of blocking the config until the GC collects it.
func (s *Service) putSecret(ctx context.Context, ref SecretRef, revisionName string, values map[string]string) error {
	err := s.secrets.Put(ctx, ref, values)
	if !errors.Is(err, ErrSecretExists) {
		return err
	}
	orphan, err := s.isOrphanSecret(ctx, ref, revisionName)
	if err != nil {
		return err
	}
	if !orphan {
		return ErrConflict
	}
	if err := s.secrets.Delete(ctx, ref); err != nil {
		return err
	}
	if err := s.secrets.Put(ctx, ref, values); errors.Is(err, ErrSecretExists) {
		return ErrConflict
	} else if err != nil {
		return err
	}
	return nil
}

func (s *Service) isOrphanSecret(ctx context.Context, ref SecretRef, revisionName string) (bool, error) {
	var existing paasv1beta1.ConfigRevision
	err := s.client.Get(ctx, client.ObjectKey{Namespace: ref.Namespace, Name: revisionName}, &existing)
	if err == nil {
		return false, nil
	}
	if !apierrors.IsNotFound(err) {
		return false, fmt.Errorf("config: look up revision %s: %w", revisionName, err)
	}
	stored, err := s.secrets.List(ctx, ref.Namespace)
	if err != nil {
		return false, err
	}
	for _, sec := range stored {
		if sec.Ref == ref {
			return time.Since(sec.CreatedAt) >= orphanSecretGrace, nil
		}
	}
	return false, nil
}

// discardSecret removes a Secret whose ConfigRevision could not be created.
// Failing here only leaks an unreferenced Secret, so it must not mask the error
// that got us here; the orphan sweep (ConfigRevision GC) collects it.
func (s *Service) discardSecret(ctx context.Context, namespace, name string) {
	if name == "" {
		return
	}
	_ = s.secrets.Delete(context.WithoutCancel(ctx), SecretRef{Namespace: namespace, Name: name})
}

// nextRevision is one more than the config's highest existing revision.
func (s *Service) nextRevision(ctx context.Context, namespace, configName string) (int32, error) {
	var list paasv1beta1.ConfigRevisionList
	if err := s.client.List(ctx, &list, client.InNamespace(namespace),
		client.MatchingLabels{paasv1beta1.LabelConfigName: configName}); err != nil {
		return 0, fmt.Errorf("config: list revisions of config %s: %w", configName, err)
	}
	var highest int32
	for i := range list.Items {
		highest = max(highest, list.Items[i].Spec.Revision)
	}
	return highest + 1, nil
}

// GetConfigRevision returns one revision. An environment that belongs to
// another project is reported exactly like a missing revision.
func (s *Service) GetConfigRevision(ctx context.Context, projectID, environmentID, name string) (*paasv1beta1.ConfigRevision, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, err
	}
	if err := validateRevisionName(name); err != nil {
		return nil, err
	}
	return s.ownedRevision(ctx, projectID, environmentID, name)
}

// ListConfigRevisions pages through the environment's revisions in name order,
// optionally only those of configName. An environment with no Environment CRD
// yet simply has none.
func (s *Service) ListConfigRevisions(ctx context.Context, projectID, environmentID, configName string, pageSize int, pageToken string) ([]paasv1beta1.ConfigRevision, string, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, "", err
	}
	if configName != "" {
		if err := validateConfigName(configName); err != nil {
			return nil, "", err
		}
	}
	after, err := pagetoken.DecodeName(pageToken)
	if err != nil {
		return nil, "", invalidArgument("page_token is malformed")
	}
	var exists bool
	exists, err = s.envs.ListScope(ctx, projectID, environmentID)
	if err != nil {
		return nil, "", err
	}
	if !exists {
		return nil, "", nil
	}
	opts := []client.ListOption{client.InNamespace(paasv1beta1.NamespaceName(environmentID))}
	if configName != "" {
		opts = append(opts, client.MatchingLabels{paasv1beta1.LabelConfigName: configName})
	}
	var list paasv1beta1.ConfigRevisionList
	if err := s.client.List(ctx, &list, opts...); err != nil {
		return nil, "", fmt.Errorf("config: list config revisions: %w", err)
	}
	items := list.Items
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	start := sort.Search(len(items), func(i int) bool { return items[i].Name > after })
	items = items[start:]
	limit := apipage.Clamp(pageSize, defaultPageSize, maxPageSize)
	if len(items) <= limit {
		return items, "", nil
	}
	return items[:limit], pagetoken.EncodeName(items[limit-1].Name), nil
}

// DeleteConfigRevision deletes a revision and its Secret and returns what was
// deleted (for the audit trail). It refuses while a Release references the
// revision: the Release would no longer start.
func (s *Service) DeleteConfigRevision(ctx context.Context, projectID, environmentID, name string) (*paasv1beta1.ConfigRevision, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, err
	}
	if err := validateRevisionName(name); err != nil {
		return nil, err
	}
	rev, err := s.ownedRevision(ctx, projectID, environmentID, name)
	if err != nil {
		return nil, err
	}
	if err := s.checkUnreferenced(ctx, rev); err != nil {
		return nil, err
	}
	if err := removeRevision(ctx, s.client, s.secrets, rev); err != nil {
		return nil, err
	}
	return rev, nil
}

// checkUnreferenced refuses while any Release of the namespace pins rev.
func (s *Service) checkUnreferenced(ctx context.Context, rev *paasv1beta1.ConfigRevision) error {
	var releases paasv1beta1.ReleaseList
	if err := s.client.List(ctx, &releases, client.InNamespace(rev.Namespace)); err != nil {
		return fmt.Errorf("config: list releases referencing %s: %w", rev.Name, err)
	}
	for i := range releases.Items {
		if releases.Items[i].Spec.ConfigRef == rev.Name {
			return fmt.Errorf("%w: release %s", ErrConfigRevisionInUse, releases.Items[i].Name)
		}
	}
	return nil
}

// ownedRevision reads a revision of an environment owned by projectID; a
// missing or foreign environment is reported as a missing revision.
func (s *Service) ownedRevision(ctx context.Context, projectID, environmentID, name string) (*paasv1beta1.ConfigRevision, error) {
	_, err := s.envs.Existing(ctx, projectID, environmentID)
	if errors.Is(err, envensure.ErrCRDMissing) || errors.Is(err, envensure.ErrProjectMismatch) {
		return nil, ErrConfigRevisionNotFound
	}
	if err != nil {
		return nil, err
	}
	var rev paasv1beta1.ConfigRevision
	err = s.client.Get(ctx, types.NamespacedName{Namespace: paasv1beta1.NamespaceName(environmentID), Name: name}, &rev)
	if apierrors.IsNotFound(err) {
		return nil, ErrConfigRevisionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("config: get config revision %s: %w", name, err)
	}
	return &rev, nil
}

// removeRevision deletes a revision's Secret and then its CRD. The Secret goes
// first: a failure there leaves a complete revision, and a failure of the CRD
// delete after it leaves a revision without its Secret, which the caller has
// established is unreferenced and which finishes deleting on a retry. Deleting
// the CRD first would instead leak the Secret values with nothing left to retry.
func removeRevision(ctx context.Context, c client.Client, secrets SecretStore, rev *paasv1beta1.ConfigRevision) error {
	if rev.Spec.SecretName != "" {
		if err := secrets.Delete(ctx, SecretRef{Namespace: rev.Namespace, Name: rev.Spec.SecretName}); err != nil {
			return err
		}
	}
	if err := c.Delete(ctx, rev); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("config: delete config revision %s: %w", rev.Name, err)
	}
	return nil
}

// requireDatabases checks every referenced Database exists in the revision's own
// Namespace. That is the same-Environment rule: a Database elsewhere is not
// found here, and its Secret would not be readable from this Namespace's Pods.
func (s *Service) requireDatabases(ctx context.Context, namespace string, refs []paasv1beta1.DatabaseRef) error {
	checked := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		if _, ok := checked[ref.DatabaseID]; ok {
			continue
		}
		var db paasv1beta1.Database
		err := s.client.Get(ctx, types.NamespacedName{Namespace: namespace, Name: ref.DatabaseID}, &db)
		if apierrors.IsNotFound(err) {
			return invalidArgument("database_refs %q: database %q does not exist in this Environment", ref.Name, ref.DatabaseID)
		}
		if err != nil {
			return fmt.Errorf("config: get database %s: %w", ref.DatabaseID, err)
		}
		checked[ref.DatabaseID] = struct{}{}
	}
	return nil
}

// requireKVStores checks every referenced KVStore exists in the revision's own Namespace, the
// same-Environment rule requireDatabases applies to Databases.
func (s *Service) requireKVStores(ctx context.Context, namespace string, refs []paasv1beta1.KVRef) error {
	checked := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		if _, ok := checked[ref.KVID]; ok {
			continue
		}
		var store paasv1beta1.KVStore
		err := s.client.Get(ctx, types.NamespacedName{Namespace: namespace, Name: ref.KVID}, &store)
		if apierrors.IsNotFound(err) {
			return invalidArgument("kv_refs %q: kvstore %q does not exist in this Environment", ref.Name, ref.KVID)
		}
		if err != nil {
			return fmt.Errorf("config: get kvstore %s: %w", ref.KVID, err)
		}
		checked[ref.KVID] = struct{}{}
	}
	return nil
}

func sortedKVRefs(refs []paasv1beta1.KVRef) []paasv1beta1.KVRef {
	if len(refs) == 0 {
		return nil
	}
	out := slices.Clone(refs)
	slices.SortFunc(out, func(a, b paasv1beta1.KVRef) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func sortedRefs(refs []paasv1beta1.DatabaseRef) []paasv1beta1.DatabaseRef {
	if len(refs) == 0 {
		return nil
	}
	out := slices.Clone(refs)
	slices.SortFunc(out, func(a, b paasv1beta1.DatabaseRef) int { return strings.Compare(a.Name, b.Name) })
	return out
}
