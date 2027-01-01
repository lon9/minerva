package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/apipage"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/namereserve"
	"github.com/lon9/minerva/pkg/resname"
	"github.com/lon9/minerva/pkg/taskowner"
	"github.com/lon9/minerva/pkg/workloadid"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

// Volume limits (ADR-0176, decided 2026-12-19). They are not measured values; they are constants
// so they can be changed once real use shows what is needed.
const (
	// MaxVolumeSizeGB is the largest one Volume may be.
	MaxVolumeSizeGB = 10
	// MaxProjectVolumes is how many Volumes one Project may have across its Environments.
	MaxProjectVolumes = 20
	// MaxEnvironmentVolumeGB is the most capacity all Volumes of one Environment may add up to.
	MaxEnvironmentVolumeGB = 50
)

// volumeNameScope is the namereserve scope of Volume names: Volumes are unique among themselves only.
const volumeNameScope = "volume"

// VolumeView is a Volume with the ids of the workloads that mount it.
type VolumeView struct {
	Volume paasv1beta1.Volume
	// UsedBy holds the ids of the Applications and Jobs that mount the Volume, sorted.
	UsedBy []string
}

// VolumeService implements the Volume operations over Volume CRDs. Like Service it has no
// database: the CRD in the Environment's Namespace is the source of truth, and the Orchestrator's
// VolumeReconciler makes the PVC.
type VolumeService struct {
	client client.Client
	envs   *envensure.Ensurer
	newID  func() string
	// quota is nil unless Project Service quota is wired in (WithVolumeQuota).
	quota VolumeQuotaReserver
	// rwxEnabled is true when the platform has a ReadWriteMany StorageClass (WithVolumeRWX).
	rwxEnabled bool
	// tasks checks the task_id of a create; nil refuses one (WithVolumeTaskChecker).
	tasks taskowner.Checker
}

// VolumeOption customises a VolumeService.
type VolumeOption func(*VolumeService)

// WithVolumeQuota makes CreateVolume reserve one unit per Volume and DeleteVolume return it.
// Without it nothing is reserved, which is only right while Project Service is not wired in.
func WithVolumeQuota(q VolumeQuotaReserver) VolumeOption {
	return func(s *VolumeService) { s.quota = q }
}

// WithVolumeRWX says whether the platform has enabled ReadWriteMany Volumes, that is whether the
// Orchestrator has an RWX StorageClass (PLATFORM_VOLUME_RWX_STORAGE_CLASS). Without it CreateVolume
// refuses access_mode READ_WRITE_MANY instead of leaving a Volume that can never be provisioned.
func WithVolumeRWX(enabled bool) VolumeOption {
	return func(s *VolumeService) { s.rwxEnabled = enabled }
}

// WithVolumeTaskChecker lets Volumes be created for a Task (ADR-0157, ADR-0176 decision 4). Without
// it, or with nil, a task_id is refused.
func WithVolumeTaskChecker(c taskowner.Checker) VolumeOption {
	return func(s *VolumeService) { s.tasks = c }
}

// NewVolumeService wires a VolumeService over a Kubernetes client and Project Service's
// environment directory.
func NewVolumeService(c client.Client, envs envensure.Directory, opts ...VolumeOption) *VolumeService {
	s := &VolumeService{client: c, envs: envensure.New(c, envs), newID: func() string { return workloadid.New(workloadid.Volume) }}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// VolumeCreateInput is the input of CreateVolume.
type VolumeCreateInput struct {
	ProjectID     string
	EnvironmentID string
	Name          string
	DisplayName   string
	SizeGB        int32
	// AccessMode defaults to ReadWriteOnce when empty. It cannot be changed afterwards.
	AccessMode paasv1beta1.VolumeAccessMode
	// DeletionProtection defaults to true when nil; false has to be asked for.
	DeletionProtection *bool
	// TaskID is the open Task that will own the Volume (ADR-0157); "" for none.
	TaskID string
}

// VolumeUpdateInput is the input of UpdateVolume: the fields of Resource named in UpdateMask
// change and the rest is kept. Resource.Etag must match the stored one.
type VolumeUpdateInput struct {
	ProjectID     string
	EnvironmentID string
	VolumeID      string
	Resource      *applicationv1.Volume
	UpdateMask    *fieldmaskpb.FieldMask
}

// CreateVolume creates a Volume in the environment's Namespace. It returns
// *envensure.NamespaceNotReadyError (retryable) until the Orchestrator has created that Namespace.
func (s *VolumeService) CreateVolume(ctx context.Context, in VolumeCreateInput) (*VolumeView, error) {
	return taskowner.Create(ctx, s.tasks, in.ProjectID, in.TaskID,
		func() (*VolumeView, error) { return s.createVolume(ctx, in) },
		func(ctx context.Context, v *VolumeView) error { return s.deleteVolume(ctx, &v.Volume) })
}

func (s *VolumeService) createVolume(ctx context.Context, in VolumeCreateInput) (*VolumeView, error) {
	if err := validateScope(in.ProjectID, in.EnvironmentID); err != nil {
		return nil, err
	}
	if err := resname.Validate(in.Name); err != nil {
		return nil, invalidArgument("name: %v", err)
	}
	if in.DisplayName == "" {
		in.DisplayName = in.Name
	}
	if err := validateVolumeDisplayName(in.DisplayName); err != nil {
		return nil, err
	}
	if err := validateVolumeSize(in.SizeGB); err != nil {
		return nil, err
	}
	accessMode, err := s.resolveAccessMode(in.AccessMode)
	if err != nil {
		return nil, err
	}
	if err := s.envs.Ensure(ctx, in.ProjectID, in.EnvironmentID); err != nil {
		return nil, err
	}
	namespace := paasv1beta1.NamespaceName(in.EnvironmentID)
	existing, err := s.listVolumes(ctx, namespace, "")
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(existing, func(v paasv1beta1.Volume) bool { return v.Spec.Name == in.Name }) {
		return nil, ErrNameTaken
	}
	if err := checkEnvironmentCapacity(existing, "", int(in.SizeGB)); err != nil {
		return nil, err
	}
	if err := s.checkProjectCount(ctx, in.ProjectID); err != nil {
		return nil, err
	}
	id := s.newID()
	reservation, err := namereserve.Reserve(ctx, s.client, namespace, volumeNameScope, in.Name, id, s.volumeExists(namespace))
	if errors.Is(err, namereserve.ErrTaken) {
		return nil, ErrNameTaken
	}
	if err != nil {
		return nil, fmt.Errorf("application: reserve volume name: %w", err)
	}
	labels := map[string]string{
		paasv1beta1.LabelProjectID:     in.ProjectID,
		paasv1beta1.LabelEnvironmentID: in.EnvironmentID,
		paasv1beta1.LabelName:          in.Name,
		paasv1beta1.LabelVolumeID:      id,
	}
	if in.TaskID != "" {
		labels[paasv1beta1.LabelVolumeTaskID] = in.TaskID
	}
	vol := &paasv1beta1.Volume{
		Name:      id,
		Namespace: namespace,
		Labels:    labels,
		Spec: paasv1beta1.VolumeSpec{
			Name: in.Name, DisplayName: in.DisplayName, SizeGB: in.SizeGB, AccessMode: accessMode,
			DeletionProtection: in.DeletionProtection == nil || *in.DeletionProtection,
		},
	}
	if s.quota != nil {
		if err := s.quota.ReserveVolumes(ctx, in.ProjectID, 1); err != nil {
			return nil, releaseReservationAfter(ctx, reservation, err)
		}
	}
	if err := s.client.Create(ctx, vol); err != nil {
		s.returnVolumeUnit(ctx, in.ProjectID)
		return nil, releaseReservationAfter(ctx, reservation, fmt.Errorf("application: create volume: %w", err))
	}
	if err := reservation.Attach(ctx, vol); err != nil {
		s.returnVolumeUnit(ctx, in.ProjectID)
		// Without the owner the name would stay reserved after the Volume is deleted, so undo the create.
		if delErr := s.client.Delete(ctx, vol); delErr != nil && !apierrors.IsNotFound(delErr) {
			err = fmt.Errorf("%w (and removing the volume failed: %v)", err, delErr)
		}
		return nil, releaseReservationAfter(ctx, reservation, fmt.Errorf("application: reserve volume name: %w", err))
	}
	return &VolumeView{Volume: *vol}, nil
}

// resolveAccessMode fills in the default and refuses a mode the platform cannot provide.
func (s *VolumeService) resolveAccessMode(mode paasv1beta1.VolumeAccessMode) (paasv1beta1.VolumeAccessMode, error) {
	switch mode {
	case "", paasv1beta1.VolumeAccessModeReadWriteOnce:
		return paasv1beta1.VolumeAccessModeReadWriteOnce, nil
	case paasv1beta1.VolumeAccessModeReadWriteMany:
		if !s.rwxEnabled {
			return "", ErrRWXNotEnabled
		}
		return mode, nil
	default:
		return "", invalidArgument("access_mode %q is not supported", mode)
	}
}

func (s *VolumeService) volumeExists(namespace string) namereserve.HolderExists {
	return func(ctx context.Context, name string) (bool, error) {
		var vol paasv1beta1.Volume
		err := s.client.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, &vol)
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return err == nil, err
	}
}

// releaseReservationAfter gives the reservation up and returns cause; a failure to release is added to it.
func releaseReservationAfter(ctx context.Context, reservation *namereserve.Reservation, cause error) error {
	if err := reservation.Release(ctx); err != nil {
		return fmt.Errorf("%w (and releasing the name failed: %v)", cause, err)
	}
	return cause
}

// GetVolume returns one Volume. An environment that belongs to another project is reported
// exactly like a missing volume.
func (s *VolumeService) GetVolume(ctx context.Context, projectID, environmentID, volumeID string) (*VolumeView, error) {
	vol, err := s.getVolume(ctx, projectID, environmentID, volumeID)
	if err != nil {
		return nil, err
	}
	users, err := s.volumeUsers(ctx, vol.Namespace)
	if err != nil {
		return nil, err
	}
	return &VolumeView{Volume: *vol, UsedBy: users[vol.Name]}, nil
}

func (s *VolumeService) getVolume(ctx context.Context, projectID, environmentID, volumeID string) (*paasv1beta1.Volume, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, err
	}
	if !workloadid.Valid(workloadid.Volume, volumeID) {
		return nil, invalidArgument("volume_id is malformed")
	}
	if _, err := s.envs.Existing(ctx, projectID, environmentID); err != nil {
		if errors.Is(err, envensure.ErrCRDMissing) || errors.Is(err, envensure.ErrProjectMismatch) {
			return nil, ErrVolumeNotFound
		}
		return nil, err
	}
	var vol paasv1beta1.Volume
	err := s.client.Get(ctx, types.NamespacedName{Namespace: paasv1beta1.NamespaceName(environmentID), Name: volumeID}, &vol)
	if apierrors.IsNotFound(err) {
		return nil, ErrVolumeNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("application: get volume %s: %w", volumeID, err)
	}
	return &vol, nil
}

func (s *VolumeService) listVolumes(ctx context.Context, namespace, name string) ([]paasv1beta1.Volume, error) {
	opts := []client.ListOption{client.InNamespace(namespace)}
	if name != "" {
		opts = append(opts, client.MatchingLabels{paasv1beta1.LabelName: name})
	}
	var list paasv1beta1.VolumeList
	if err := s.client.List(ctx, &list, opts...); err != nil {
		return nil, fmt.Errorf("application: list volumes: %w", err)
	}
	return list.Items, nil
}

// ListVolumes pages through the environment's Volumes in id order; a non-empty name keeps only
// the Volume with that name. An environment with no Environment CRD yet simply has no Volumes.
func (s *VolumeService) ListVolumes(ctx context.Context, projectID, environmentID, name string, pageSize int, pageToken string) ([]VolumeView, string, error) {
	if err := validateScope(projectID, environmentID); err != nil {
		return nil, "", err
	}
	exists, err := s.envs.ListScope(ctx, projectID, environmentID)
	if err != nil {
		return nil, "", err
	}
	if !exists {
		return nil, "", nil
	}
	after, err := decodePageToken(pageToken)
	if err != nil {
		return nil, "", err
	}
	namespace := paasv1beta1.NamespaceName(environmentID)
	items, err := s.listVolumes(ctx, namespace, name)
	if err != nil {
		return nil, "", err
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	start := sort.Search(len(items), func(i int) bool { return items[i].Name > after })
	items = items[start:]
	limit := apipage.Clamp(pageSize, defaultPageSize, maxPageSize)
	next := ""
	if len(items) > limit {
		items, next = items[:limit], encodePageToken(items[limit-1].Name)
	}
	users, err := s.volumeUsers(ctx, namespace)
	if err != nil {
		return nil, "", err
	}
	out := make([]VolumeView, len(items))
	for i := range items {
		out[i] = VolumeView{Volume: items[i], UsedBy: users[items[i].Name]}
	}
	return out, next, nil
}

// volumeUsers maps each Volume id to the sorted ids of the Applications, Jobs and Workspaces mounting it.
func (s *VolumeService) volumeUsers(ctx context.Context, namespace string) (map[string][]string, error) {
	var apps paasv1beta1.ApplicationList
	if err := s.client.List(ctx, &apps, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("application: list applications: %w", err)
	}
	var jobs paasv1beta1.JobList
	if err := s.client.List(ctx, &jobs, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("application: list jobs: %w", err)
	}
	var workspaces paasv1beta1.WorkspaceList
	if err := s.client.List(ctx, &workspaces, client.InNamespace(namespace)); err != nil {
		return nil, fmt.Errorf("application: list workspaces: %w", err)
	}
	users := map[string][]string{}
	for i := range workspaces.Items {
		for _, m := range workspaces.Items[i].Spec.Volumes {
			if !slices.Contains(users[m.VolumeRef], workspaces.Items[i].Name) {
				users[m.VolumeRef] = append(users[m.VolumeRef], workspaces.Items[i].Name)
			}
		}
	}
	for i := range apps.Items {
		for _, m := range apps.Items[i].Spec.Volumes {
			users[m.VolumeRef] = append(users[m.VolumeRef], apps.Items[i].Name)
		}
	}
	for i := range jobs.Items {
		for _, m := range jobs.Items[i].Spec.Volumes {
			users[m.VolumeRef] = append(users[m.VolumeRef], jobs.Items[i].Name)
		}
	}
	for _, ids := range users {
		sort.Strings(ids)
	}
	return users, nil
}

// volumeUpdatablePaths are the fields UpdateVolume can change. name may be listed only at its
// current value (fieldmask.CheckImmutable has refused any change by then).
var volumeUpdatablePaths = []string{"name", "display_name", "displayName", "size_gb", "sizeGb", "deletion_protection", "deletionProtection"}

// UpdateVolume changes display_name, size_gb and deletion_protection. size_gb can only grow and
// the Environment's total may not pass its limit. The Orchestrator writes the same object
// (status), so a conflict is routine and the read-modify-write is retried before giving up.
func (s *VolumeService) UpdateVolume(ctx context.Context, in VolumeUpdateInput) (*VolumeView, error) {
	resource := in.Resource
	if resource == nil {
		resource = &applicationv1.Volume{}
	}
	paths, err := fieldmask.Resolve(resource, in.UpdateMask)
	if err != nil {
		return nil, invalidArgument("%v", err)
	}
	for _, p := range paths {
		if !slices.Contains(volumeUpdatablePaths, p) {
			return nil, invalidArgument("update_mask: %q cannot be updated (updatable: displayName, sizeGb, deletionProtection)", p)
		}
	}
	var updated *paasv1beta1.Volume
	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		vol, err := s.getVolume(ctx, in.ProjectID, in.EnvironmentID, in.VolumeID)
		if err != nil {
			return err
		}
		spec, err := s.updatedVolumeSpec(ctx, vol, resource, paths)
		if err != nil {
			return err
		}
		vol.Spec = spec
		if err := s.client.Update(ctx, vol); err != nil {
			return err
		}
		updated = vol
		return nil
	})
	switch {
	case apierrors.IsConflict(err):
		return nil, ErrConflict
	case err != nil && !isVolumeDomainError(err):
		return nil, fmt.Errorf("application: update volume %s: %w", in.VolumeID, err)
	case err != nil:
		return nil, err
	}
	return s.GetVolume(ctx, in.ProjectID, in.EnvironmentID, updated.Name)
}

func (s *VolumeService) updatedVolumeSpec(ctx context.Context, vol *paasv1beta1.Volume, resource *applicationv1.Volume, paths []string) (paasv1beta1.VolumeSpec, error) {
	current := volumeToProto(&VolumeView{Volume: *vol})
	if err := fieldmask.CheckImmutable(current, resource, paths); err != nil {
		return vol.Spec, err
	}
	if err := etag.Check(current.GetEtag(), resource.GetEtag()); err != nil {
		return vol.Spec, err
	}
	merged := proto.Clone(current).(*applicationv1.Volume)
	if err := fieldmask.Apply(merged, resource, paths); err != nil {
		return vol.Spec, invalidArgument("%v", err)
	}
	spec := vol.Spec
	spec.DisplayName = merged.GetDisplayName()
	spec.DeletionProtection = merged.GetDeletionProtection()
	spec.SizeGB = merged.GetSizeGb()
	if err := validateVolumeDisplayName(spec.DisplayName); err != nil {
		return spec, err
	}
	if spec.SizeGB == vol.Spec.SizeGB {
		return spec, nil
	}
	if spec.SizeGB < vol.Spec.SizeGB {
		return spec, invalidArgument("size_gb can only be increased (currently %d)", vol.Spec.SizeGB)
	}
	if err := validateVolumeSize(spec.SizeGB); err != nil {
		return spec, err
	}
	siblings, err := s.listVolumes(ctx, vol.Namespace, "")
	if err != nil {
		return spec, err
	}
	return spec, checkEnvironmentCapacity(siblings, vol.Name, int(spec.SizeGB))
}

// DeleteVolume deletes the Volume CRD; the PVC is owned by it and goes with it. It is refused
// while deletion protection is on and while a workload mounts the Volume.
func (s *VolumeService) DeleteVolume(ctx context.Context, projectID, environmentID, volumeID string) error {
	vol, err := s.getVolume(ctx, projectID, environmentID, volumeID)
	if err != nil {
		return err
	}
	if vol.Spec.DeletionProtection {
		return ErrVolumeProtected
	}
	users, err := s.volumeUsers(ctx, vol.Namespace)
	if err != nil {
		return err
	}
	if used := users[vol.Name]; len(used) > 0 {
		return fmt.Errorf("%w: mounted by %s; remove the mount first", ErrVolumeInUse, strings.Join(used, ", "))
	}
	return s.deleteVolume(ctx, vol)
}

// deleteVolume deletes the CRD and returns its quota unit. It checks nothing: DeleteVolume and
// PurgeTask have already, and the undo of a create must remove a protected Volume too.
func (s *VolumeService) deleteVolume(ctx context.Context, vol *paasv1beta1.Volume) error {
	// The finalizer keeps a deleted Volume until its claim is gone, so it can be asked for again, also
	// by two callers at once. Only the call whose delete took effect returns the unit.
	deleted := false
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var current paasv1beta1.Volume
		if err := s.client.Get(ctx, client.ObjectKeyFromObject(vol), &current); err != nil {
			return client.IgnoreNotFound(err)
		}
		if !current.DeletionTimestamp.IsZero() {
			return nil
		}
		err := s.client.Delete(ctx, &current, client.Preconditions{ResourceVersion: &current.ResourceVersion})
		deleted = err == nil
		return client.IgnoreNotFound(err)
	})
	if err != nil {
		return fmt.Errorf("application: delete volume %s: %w", vol.Name, err)
	}
	if deleted {
		s.returnVolumeUnit(ctx, vol.Labels[paasv1beta1.LabelProjectID])
	}
	return nil
}

// returnVolumeUnit hands a unit back after its Volume is gone or never came to exist. A failure
// is logged rather than failing the request: the Volume is already settled either way, and the
// unit stays reserved until the next quota reports correct it (pkg/quotareport).
func (s *VolumeService) returnVolumeUnit(ctx context.Context, projectID string) {
	if s.quota == nil {
		return
	}
	// The request may be the very thing that was cancelled.
	if err := s.quota.ReserveVolumes(context.WithoutCancel(ctx), projectID, -1); err != nil {
		slog.WarnContext(ctx, "application: return volume quota", "project_id", projectID, "error", err)
	}
}

// checkProjectCount refuses a Volume that would take the Project over MaxProjectVolumes. The Volumes
// are listed on the cluster the request is routed to, across the Project's Environments; those
// being deleted count, because they still hold their disks.
func (s *VolumeService) checkProjectCount(ctx context.Context, projectID string) error {
	var list paasv1beta1.VolumeList
	if err := s.client.List(ctx, &list, client.MatchingLabels{paasv1beta1.LabelProjectID: projectID}); err != nil {
		return fmt.Errorf("application: list project volumes: %w", err)
	}
	if len(list.Items)+1 > MaxProjectVolumes {
		return fmt.Errorf("%w: a Project may have at most %d Volumes", ErrVolumeQuotaExceeded, MaxProjectVolumes)
	}
	return nil
}

// checkEnvironmentCapacity refuses a Volume of sizeGB when, with the other Volumes of the
// Environment (except skipID, the one being resized), it would pass MaxEnvironmentVolumeGB.
func checkEnvironmentCapacity(volumes []paasv1beta1.Volume, skipID string, sizeGB int) error {
	total := sizeGB
	for i := range volumes {
		if volumes[i].Name != skipID {
			total += int(volumes[i].Spec.SizeGB)
		}
	}
	if total > MaxEnvironmentVolumeGB {
		return fmt.Errorf("%w: an Environment may hold at most %d GiB of Volumes (this would make %d)", ErrVolumeQuotaExceeded, MaxEnvironmentVolumeGB, total)
	}
	return nil
}

func validateVolumeSize(sizeGB int32) error {
	if sizeGB < 1 || sizeGB > MaxVolumeSizeGB {
		return invalidArgument("size_gb must be between 1 and %d", MaxVolumeSizeGB)
	}
	return nil
}

func validateVolumeDisplayName(name string) error {
	if name == "" || len([]rune(name)) > maxDisplayNameRunes {
		return invalidArgument("display_name must be 1-%d characters", maxDisplayNameRunes)
	}
	return nil
}

func isVolumeDomainError(err error) bool {
	var notReady *envensure.NamespaceNotReadyError
	return errors.Is(err, ErrVolumeNotFound) || errors.Is(err, ErrInvalidArgument) || errors.Is(err, ErrConflict) ||
		errors.Is(err, ErrNameTaken) || errors.Is(err, ErrVolumeQuotaExceeded) || errors.Is(err, ErrRWXNotEnabled) ||
		errors.Is(err, fieldmask.ErrImmutable) || errors.Is(err, etag.ErrMismatch) || errors.Is(err, etag.ErrRequired) ||
		errors.Is(err, envensure.ErrEnvironmentNotFound) || errors.As(err, &notReady)
}
