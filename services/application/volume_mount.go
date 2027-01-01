package application

import (
	"context"
	"fmt"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/workloadid"
)

const (
	maxVolumeMounts    = 8
	maxMountPathLength = 128
)

// forbiddenMountPrefixes are where a Volume must not appear: they hold the container's own
// runtime state, and mounting over them would hide or replace it. The CRD enforces the same list.
var forbiddenMountPrefixes = []string{"/proc", "/sys", "/dev", "/etc", "/var/run"}

// validateVolumeMounts checks the shape of a workload's mounts, without looking at the cluster:
// ids, paths and uniqueness. The Volume CRD's rules and this function are two copies of one rule
// set so that a caller gets INVALID_ARGUMENT instead of an opaque API-server rejection.
func validateVolumeMounts(mounts []paasv1beta1.VolumeMount) error {
	if len(mounts) > maxVolumeMounts {
		return invalidArgument("volumes: at most %d volumes may be mounted", maxVolumeMounts)
	}
	seenVolume := map[string]bool{}
	seenPath := map[string]bool{}
	for _, m := range mounts {
		if !workloadid.Valid(workloadid.Volume, m.VolumeRef) {
			return invalidArgument("volumes: volume_id %q is malformed", m.VolumeRef)
		}
		if err := validateMountPath(m.MountPath); err != nil {
			return err
		}
		if seenVolume[m.VolumeRef] {
			return invalidArgument("volumes: volume %s is mounted twice", m.VolumeRef)
		}
		if seenPath[m.MountPath] {
			return invalidArgument("volumes: mount_path %s is used twice", m.MountPath)
		}
		seenVolume[m.VolumeRef], seenPath[m.MountPath] = true, true
	}
	return nil
}

func validateMountPath(p string) error {
	switch {
	case p == "" || !strings.HasPrefix(p, "/"):
		return invalidArgument("volumes: mount_path %q must be an absolute path", p)
	case len(p) > maxMountPathLength:
		return invalidArgument("volumes: mount_path must be at most %d characters", maxMountPathLength)
	case strings.Contains(p, "..") || strings.Contains(p, "//"):
		return invalidArgument("volumes: mount_path %q must not contain .. or //", p)
	case p == "/":
		return invalidArgument("volumes: mount_path must not be /")
	}
	for _, prefix := range forbiddenMountPrefixes {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return invalidArgument("volumes: mount_path %q must not be /, /proc, /sys, /dev, /etc, /var/run or below them", p)
		}
	}
	return nil
}

// requireSingleReplica refuses a scaling policy that allows more than one replica for a workload
// with a ReadWriteOnce Volume: a second Pod could not attach it. An unset policy is one replica.
// The mounts carry the access modes of their Volumes (withAccessModes).
func requireSingleReplica(scaling *paasv1beta1.ScalingPolicy, mounts []paasv1beta1.VolumeMount) error {
	held := slices.ContainsFunc(mounts, func(m paasv1beta1.VolumeMount) bool {
		return m.AccessMode != paasv1beta1.VolumeAccessModeReadWriteMany
	})
	if held && scaling != nil && (scaling.MinReplicas != 1 || scaling.MaxReplicas != 1) {
		return invalidArgument("an Application with a ReadWriteOnce volume runs exactly one replica: scaling.min_replicas and max_replicas must both be 1")
	}
	return nil
}

// withAccessModes returns a copy of the mounts that says of each what its Volume's access mode is.
// The volumes are read, so a mount of one that is not there is refused.
func withAccessModes(ctx context.Context, c client.Client, namespace string, mounts []paasv1beta1.VolumeMount) ([]paasv1beta1.VolumeMount, error) {
	out := slices.Clone(mounts)
	for i, m := range out {
		vol, err := mountedVolume(ctx, c, namespace, m.VolumeRef)
		if err != nil {
			return nil, err
		}
		out[i].AccessMode = vol.Spec.AccessMode
	}
	return out, nil
}

func mountedVolume(ctx context.Context, c client.Client, namespace, volumeID string) (*paasv1beta1.Volume, error) {
	var vol paasv1beta1.Volume
	err := c.Get(ctx, types.NamespacedName{Namespace: namespace, Name: volumeID}, &vol)
	if apierrors.IsNotFound(err) {
		return nil, fmt.Errorf("%w: %s", ErrVolumeNotFound, volumeID)
	}
	if err != nil {
		return nil, fmt.Errorf("application: get volume %s: %w", volumeID, err)
	}
	return &vol, nil
}

// checkMountedVolumes confirms every mounted Volume exists in the Namespace and is not being
// deleted, and that no other Application or Job (ownerID is excluded, so an update does not
// collide with itself) mounts it. A ReadWriteOnce Volume has one holder; a second one would
// leave its Pod pending forever, so the mount is refused here rather than discovered at run time.
func checkMountedVolumes(ctx context.Context, c client.Client, namespace, ownerID string, mounts []paasv1beta1.VolumeMount) error {
	if len(mounts) == 0 {
		return nil
	}
	for _, m := range mounts {
		vol, err := mountedVolume(ctx, c, namespace, m.VolumeRef)
		if err != nil {
			return err
		}
		if !vol.DeletionTimestamp.IsZero() {
			return fmt.Errorf("%w: volume %s is being deleted", ErrVolumeInUse, m.VolumeRef)
		}
	}
	var apps paasv1beta1.ApplicationList
	if err := c.List(ctx, &apps, client.InNamespace(namespace)); err != nil {
		return fmt.Errorf("application: list applications: %w", err)
	}
	var jobs paasv1beta1.JobList
	if err := c.List(ctx, &jobs, client.InNamespace(namespace)); err != nil {
		return fmt.Errorf("application: list jobs: %w", err)
	}
	wanted := make([]string, len(mounts))
	for i, m := range mounts {
		wanted[i] = m.VolumeRef
	}
	for i := range apps.Items {
		if holder := &apps.Items[i]; holder.Name != ownerID && mountsAny(holder.Spec.Volumes, wanted) {
			return fmt.Errorf("%w: already mounted by Application %s", ErrVolumeInUse, holder.Name)
		}
	}
	for i := range jobs.Items {
		if holder := &jobs.Items[i]; holder.Name != ownerID && mountsAny(holder.Spec.Volumes, wanted) {
			return fmt.Errorf("%w: already mounted by Job %s", ErrVolumeInUse, holder.Name)
		}
	}
	return nil
}

func mountsAny(mounts []paasv1beta1.VolumeMount, volumeIDs []string) bool {
	return slices.ContainsFunc(mounts, func(m paasv1beta1.VolumeMount) bool { return slices.Contains(volumeIDs, m.VolumeRef) })
}
