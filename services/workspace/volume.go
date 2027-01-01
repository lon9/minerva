package workspace

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/workloadid"
)

// ErrVolumeUnusable means a Volume cannot be shown in a workspace: it is not in the Environment,
// it is being deleted, or it is not ReadWriteMany.
var ErrVolumeUnusable = errors.New("workspace: the volume cannot be shown in a workspace")

const (
	// maxWorkspaceVolumes is how many Volumes one workspace shows: each may appear twice (its own
	// directory and shared/), and the CRD allows four mounts.
	maxWorkspaceVolumes = 2
	maxMountPathLength  = 128
	// workspaceDir is the working directory the Orchestrator mounts the workspace's own disk on.
	workspaceDir = "/workspace"
	// sharedSubPath is the read-only directory of a Volume every workspace may see.
	sharedSubPath = "shared"
)

// forbiddenMountPrefixes are where a Volume must not appear (the same list as the Volume mounts
// of Applications and the CRD).
var forbiddenMountPrefixes = []string{"/proc", "/sys", "/dev", "/etc", "/var/run"}

// taskIDPattern is the canonical form of a Task id (a UUID). It is part of a path, so nothing
// else is let through.
var taskIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// VolumeMountInput asks to show a ReadWriteMany Volume in a workspace.
type VolumeMountInput struct {
	VolumeID string
	// MountPath is where the workspace's own writable directory of the Volume appears.
	MountPath string
	// SharedMountPath, when set, is where the Volume's shared/ directory appears, read-only.
	SharedMountPath string
}

// validateVolumeRequest checks the shape of the Volume part of a create, without the cluster.
func validateVolumeRequest(in CreateInput) error {
	if len(in.Volumes) == 0 {
		if in.TaskID != "" {
			return invalidArgument("task_id is only used with volumes")
		}
		return nil
	}
	if len(in.Volumes) > maxWorkspaceVolumes {
		return invalidArgument("volumes: at most %d volumes may be shown", maxWorkspaceVolumes)
	}
	if in.TaskID != "" && !taskIDPattern.MatchString(in.TaskID) {
		return invalidArgument("task_id must be a task id (a UUID)")
	}
	seenVolume := map[string]bool{}
	seenPath := map[string]bool{workspaceDir: true}
	for _, v := range in.Volumes {
		if !workloadid.Valid(workloadid.Volume, v.VolumeID) {
			return invalidArgument("volumes: volume_id %q is malformed", v.VolumeID)
		}
		if seenVolume[v.VolumeID] {
			return invalidArgument("volumes: volume %s is listed twice", v.VolumeID)
		}
		seenVolume[v.VolumeID] = true
		paths := []string{v.MountPath}
		if v.SharedMountPath != "" {
			paths = append(paths, v.SharedMountPath)
		}
		for _, p := range paths {
			if err := validateMountPath(p); err != nil {
				return err
			}
			if seenPath[p] {
				return invalidArgument("volumes: path %s is used twice (or is %s)", p, workspaceDir)
			}
			seenPath[p] = true
		}
	}
	return nil
}

func validateMountPath(p string) error {
	switch {
	case p == "" || !strings.HasPrefix(p, "/"):
		return invalidArgument("volumes: mount_path %q must be an absolute path", p)
	case len(p) > maxMountPathLength:
		return invalidArgument("volumes: mount_path must be at most %d characters", maxMountPathLength)
	case strings.Contains(p, "..") || strings.Contains(p, "//") || strings.HasSuffix(p, "/"):
		return invalidArgument("volumes: mount_path %q must not contain .., // or end with /", p)
	}
	for _, prefix := range forbiddenMountPrefixes {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return invalidArgument("volumes: mount_path %q must not be under /proc, /sys, /dev, /etc or /var/run", p)
		}
	}
	return nil
}

// checkVolumes confirms every requested Volume is in the Environment's Namespace, belongs to the
// Project, is not being deleted and is ReadWriteMany. A ReadWriteOnce Volume would pin the
// workspace to one node and be shared with nobody.
func (s *Service) checkVolumes(ctx context.Context, namespace, projectID string, mounts []VolumeMountInput) error {
	for _, m := range mounts {
		var vol paasv1beta1.Volume
		err := s.client.Get(ctx, types.NamespacedName{Namespace: namespace, Name: m.VolumeID}, &vol)
		switch {
		case apierrors.IsNotFound(err), err == nil && vol.Labels[paasv1beta1.LabelProjectID] != projectID:
			return fmt.Errorf("%w: volume %s is not in this Environment", ErrVolumeUnusable, m.VolumeID)
		case err != nil:
			return fmt.Errorf("workspace: get volume %s: %w", m.VolumeID, err)
		case !vol.DeletionTimestamp.IsZero():
			return fmt.Errorf("%w: volume %s is being deleted", ErrVolumeUnusable, m.VolumeID)
		case vol.Spec.AccessMode != paasv1beta1.VolumeAccessModeReadWriteMany:
			return fmt.Errorf("%w: volume %s is not READ_WRITE_MANY", ErrVolumeUnusable, m.VolumeID)
		}
	}
	return nil
}

// volumeMounts builds the CRD mounts. The directory is chosen here, never by the caller: the
// task's, or the workspace's own when it has no task, so that no workspace sees another's files.
func volumeMounts(in CreateInput, workspaceID string) []paasv1beta1.WorkspaceVolumeMount {
	own := "workspaces/" + workspaceID
	if in.TaskID != "" {
		own = "tasks/" + in.TaskID
	}
	var out []paasv1beta1.WorkspaceVolumeMount
	for _, v := range in.Volumes {
		out = append(out, paasv1beta1.WorkspaceVolumeMount{VolumeRef: v.VolumeID, MountPath: v.MountPath, SubPath: own})
		if v.SharedMountPath != "" {
			out = append(out, paasv1beta1.WorkspaceVolumeMount{VolumeRef: v.VolumeID, MountPath: v.SharedMountPath, SubPath: sharedSubPath, ReadOnly: true})
		}
	}
	return out
}
