package build

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	// defaultFollowPollInterval is how often the Pod's state is re-read while a
	// container has not started or the Pod has not been created.
	defaultFollowPollInterval = 2 * time.Second
	// defaultFollowPodWait bounds the wait for a Build's Pod to appear: a queued
	// Build (ADR-0083) waits for its turn, so this is generous.
	defaultFollowPodWait = 2 * time.Minute
)

// PodLogFollower streams the log of one container of a Pod, returning once the
// container has finished (or ctx ends). Each send carries whole lines.
type PodLogFollower interface {
	FollowContainerLog(ctx context.Context, namespace, pod, container string, send func([]byte) error) error
}

// WithPodLogFollower enables FollowBuildLogs, reading live Pod logs (ADR-0138).
func WithPodLogFollower(f PodLogFollower) ServiceOption {
	return func(s *Service) { s.follower = f }
}

// WithFollowPolling sets how often a not-yet-started Pod is re-read and how long
// a missing Pod is waited for; non-positive values keep the defaults.
func WithFollowPolling(interval, podWait time.Duration) ServiceOption {
	return func(s *Service) {
		if interval > 0 {
			s.followInterval = interval
		}
		if podWait > 0 {
			s.followPodWait = podWait
		}
	}
}

// FollowBuildLogs streams the log of one Build to send as it is written, in the
// same shape GetBuildLogs returns it (ADR-0138). It returns nil once every
// container has finished. A Build whose Pod is gone is served from the archive.
func (s *Service) FollowBuildLogs(ctx context.Context, projectID, environmentID, buildID string, send func([]byte) error) error {
	if s.follower == nil {
		return ErrLogsDisabled
	}
	b, err := s.GetBuild(ctx, projectID, environmentID, buildID)
	if err != nil {
		return err
	}
	pod, err := s.awaitBuildPod(ctx, b)
	if err != nil {
		return err
	}
	if pod == nil {
		return s.sendArchivedLog(ctx, b, send)
	}
	return s.followPod(ctx, b.Namespace, pod, send)
}

// awaitBuildPod returns the Build's Pod, or nil when the Build is over and has
// no Pod (the archive, if any, is then the only log). A Build that has not ended
// is waited on for its Pod, up to followPodWait.
func (s *Service) awaitBuildPod(ctx context.Context, b *paasv1beta1.Build) (*corev1.Pod, error) {
	deadline := time.Now().Add(s.followPodWait)
	for {
		var pod corev1.Pod
		switch err := s.client.Get(ctx, client.ObjectKeyFromObject(b), &pod); {
		case err == nil:
			return &pod, nil
		case !apierrors.IsNotFound(err):
			return nil, fmt.Errorf("build: get pod of %s: %w", b.Name, err)
		}
		if b.Status.LogsRef != "" {
			return nil, nil
		}
		if buildEnded(b) || time.Now().After(deadline) {
			return nil, ErrLogNotFound
		}
		if err := sleepContext(ctx, s.followInterval); err != nil {
			return nil, err
		}
		fresh, err := s.GetBuild(ctx, b.Labels[paasv1beta1.LabelProjectID], b.Labels[paasv1beta1.LabelEnvironmentID], b.Name)
		if err != nil {
			return nil, err
		}
		b = fresh
	}
}

func buildEnded(b *paasv1beta1.Build) bool {
	switch b.Status.Phase {
	case paasv1beta1.BuildPhaseSucceeded, paasv1beta1.BuildPhaseFailed, paasv1beta1.BuildPhaseCancelled:
		return true
	}
	return false
}

func (s *Service) sendArchivedLog(ctx context.Context, b *paasv1beta1.Build, send func([]byte) error) error {
	if s.logs == nil {
		return ErrLogsDisabled
	}
	data, err := s.GetBuildLogs(ctx, b.Labels[paasv1beta1.LabelProjectID], b.Labels[paasv1beta1.LabelEnvironmentID], b.Name)
	if err != nil {
		return err
	}
	return send(data)
}

// followPod streams the init containers, then the containers, each under a
// heading, waiting for each to start before reading it.
func (s *Service) followPod(ctx context.Context, namespace string, pod *corev1.Pod, send func([]byte) error) error {
	containers := append(append([]corev1.Container{}, pod.Spec.InitContainers...), pod.Spec.Containers...)
	for _, c := range containers {
		if err := send([]byte(fmt.Sprintf("==> %s <==\n", c.Name))); err != nil {
			return err
		}
		started, err := s.awaitContainerStart(ctx, namespace, pod.Name, c.Name)
		if err != nil {
			return err
		}
		if !started {
			if err := send([]byte("(log unavailable: container did not start)\n")); err != nil {
				return err
			}
			continue
		}
		if err := s.follower.FollowContainerLog(ctx, namespace, pod.Name, c.Name, send); err != nil {
			return err
		}
	}
	return nil
}

// awaitContainerStart reports whether the container started (it is running or
// has terminated). A container still waiting, or not yet reported, when the Pod
// has ended never will.
func (s *Service) awaitContainerStart(ctx context.Context, namespace, podName, container string) (bool, error) {
	for {
		var pod corev1.Pod
		if err := s.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: podName}, &pod); err != nil {
			if apierrors.IsNotFound(err) {
				return false, nil
			}
			return false, fmt.Errorf("build: get pod %s: %w", podName, err)
		}
		// No status yet (a Pod just created) is the same as Waiting: the kubelet has not reported.
		if st := containerState(&pod, container); st != nil && st.Waiting == nil {
			return true, nil
		}
		if pod.Status.Phase == corev1.PodFailed || pod.Status.Phase == corev1.PodSucceeded {
			return false, nil
		}
		if err := sleepContext(ctx, s.followInterval); err != nil {
			return false, err
		}
	}
}

func containerState(pod *corev1.Pod, name string) *corev1.ContainerState {
	for _, list := range [][]corev1.ContainerStatus{pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses} {
		for i := range list {
			if list[i].Name == name {
				return &list[i].State
			}
		}
	}
	return nil
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return fmt.Errorf("build: %w", ctx.Err())
	case <-t.C:
		return nil
	}
}
