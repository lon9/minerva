package build_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

const followBuildName = "bld-aaaaaaaaaa"

// fakeFollower serves a fixed log per container and records the order it was asked in.
type fakeFollower struct {
	logs  map[string]string
	order []string
	err   error
}

func (f *fakeFollower) FollowContainerLog(_ context.Context, namespace, pod, container string, send func([]byte) error) error {
	f.order = append(f.order, container)
	if f.err != nil {
		return f.err
	}
	return send([]byte(f.logs[container]))
}

func collect() (func([]byte) error, func() string) {
	var mu sync.Mutex
	var sb strings.Builder
	return func(p []byte) error {
			mu.Lock()
			defer mu.Unlock()
			sb.Write(p)
			return nil
		}, func() string {
			mu.Lock()
			defer mu.Unlock()
			return sb.String()
		}
}

func followPod(init, main string, initState, mainState corev1.ContainerState, phase corev1.PodPhase) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: followBuildName, Namespace: testNS},
		Spec: corev1.PodSpec{
			InitContainers: []corev1.Container{{Name: init}},
			Containers:     []corev1.Container{{Name: main}},
		},
		Status: corev1.PodStatus{
			Phase:                 phase,
			InitContainerStatuses: []corev1.ContainerStatus{{Name: init, State: initState}},
			ContainerStatuses:     []corev1.ContainerStatus{{Name: main, State: mainState}},
		},
	}
}

var (
	stateWaiting    = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "PodInitializing"}}
	stateRunning    = corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
	stateTerminated = corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{}}
)

func phasedBuild(phase paasv1beta1.BuildPhase, logsRef string) *paasv1beta1.Build {
	b := archivedBuild(followBuildName, logsRef)
	b.Status.Phase = phase
	return b
}

func newFollowService(t *testing.T, f build.PodLogFollower, logs build.LogReader, objs ...client.Object) *build.Service {
	t.Helper()
	objs = append([]client.Object{environment(testProject, true)}, objs...)
	opts := []build.ServiceOption{
		build.WithPodLogFollower(f),
		build.WithFollowPolling(2*time.Millisecond, 60*time.Millisecond),
	}
	if logs != nil {
		opts = append(opts, build.WithLogReader(logs))
	}
	return build.NewService(newClient(t, objs...), opts...)
}

func TestService_FollowBuildLogs(t *testing.T) {
	t.Run("streams the init containers then the main container, each under a heading", func(t *testing.T) {
		f := &fakeFollower{logs: map[string]string{"clone": "cloned\n", "build": "built\n"}}
		pod := followPod("clone", "build", stateTerminated, stateRunning, corev1.PodRunning)
		svc := newFollowService(t, f, nil, phasedBuild(paasv1beta1.BuildPhaseRunning, ""), pod)
		send, got := collect()

		err := svc.FollowBuildLogs(context.Background(), testProject, testEnvID, followBuildName, send)

		require.NoError(t, err)
		require.Equal(t, "==> clone <==\ncloned\n==> build <==\nbuilt\n", got())
		require.Equal(t, []string{"clone", "build"}, f.order)
	})
	t.Run("waits for a container that has not started and follows it once it runs", func(t *testing.T) {
		f := &fakeFollower{logs: map[string]string{"clone": "cloned\n", "build": "built\n"}}
		pod := followPod("clone", "build", stateTerminated, stateWaiting, corev1.PodPending)
		c := newClient(t, environment(testProject, true), phasedBuild(paasv1beta1.BuildPhaseRunning, ""), pod)
		svc := build.NewService(c, build.WithPodLogFollower(f), build.WithFollowPolling(2*time.Millisecond, 2*time.Second))
		go func() {
			time.Sleep(20 * time.Millisecond)
			var p corev1.Pod
			_ = c.Get(context.Background(), client.ObjectKeyFromObject(pod), &p)
			p.Status.ContainerStatuses[0].State = stateRunning
			_ = c.Status().Update(context.Background(), &p)
		}()
		send, got := collect()

		err := svc.FollowBuildLogs(context.Background(), testProject, testEnvID, followBuildName, send)

		require.NoError(t, err)
		require.Equal(t, "==> clone <==\ncloned\n==> build <==\nbuilt\n", got())
	})
	t.Run("waits while the Pod has no container statuses yet", func(t *testing.T) {
		// Found on the Kind stack: a Pod just created has empty statuses, which was read as "never started".
		f := &fakeFollower{logs: map[string]string{"clone": "cloned\n", "build": "built\n"}}
		pod := followPod("clone", "build", stateTerminated, stateRunning, corev1.PodPending)
		pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses = nil, nil
		c := newClient(t, environment(testProject, true), phasedBuild(paasv1beta1.BuildPhasePending, ""), pod)
		svc := build.NewService(c, build.WithPodLogFollower(f), build.WithFollowPolling(2*time.Millisecond, 2*time.Second))
		go func() {
			time.Sleep(20 * time.Millisecond)
			var p corev1.Pod
			_ = c.Get(context.Background(), client.ObjectKeyFromObject(pod), &p)
			p.Status.InitContainerStatuses = []corev1.ContainerStatus{{Name: "clone", State: stateTerminated}}
			p.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "build", State: stateRunning}}
			_ = c.Status().Update(context.Background(), &p)
		}()
		send, got := collect()

		err := svc.FollowBuildLogs(context.Background(), testProject, testEnvID, followBuildName, send)

		require.NoError(t, err)
		require.Equal(t, "==> clone <==\ncloned\n==> build <==\nbuilt\n", got())
	})
	t.Run("notes a container that never started because the Pod already ended", func(t *testing.T) {
		f := &fakeFollower{logs: map[string]string{"clone": "boom\n"}}
		pod := followPod("clone", "build", stateTerminated, stateWaiting, corev1.PodFailed)
		svc := newFollowService(t, f, nil, phasedBuild(paasv1beta1.BuildPhaseFailed, ""), pod)
		send, got := collect()

		err := svc.FollowBuildLogs(context.Background(), testProject, testEnvID, followBuildName, send)

		require.NoError(t, err)
		require.Equal(t, "==> clone <==\nboom\n==> build <==\n(log unavailable: container did not start)\n", got())
	})
	t.Run("sends the archived log of a finished build whose Pod is gone", func(t *testing.T) {
		logs := &fakeLogReader{data: []byte("==> build <==\nok\n")}
		svc := newFollowService(t, &fakeFollower{}, logs, phasedBuild(paasv1beta1.BuildPhaseSucceeded, "s3://sys-build-logs/x"))
		send, got := collect()

		err := svc.FollowBuildLogs(context.Background(), testProject, testEnvID, followBuildName, send)

		require.NoError(t, err)
		require.Equal(t, "==> build <==\nok\n", got())
	})
	t.Run("a finished build with no Pod and no archive reports ErrLogNotFound", func(t *testing.T) {
		svc := newFollowService(t, &fakeFollower{}, &fakeLogReader{}, phasedBuild(paasv1beta1.BuildPhaseSucceeded, ""))
		send, _ := collect()

		err := svc.FollowBuildLogs(context.Background(), testProject, testEnvID, followBuildName, send)

		require.ErrorIs(t, err, build.ErrLogNotFound)
	})
	t.Run("a running build whose Pod never appears reports ErrLogNotFound after the wait", func(t *testing.T) {
		svc := newFollowService(t, &fakeFollower{}, nil, phasedBuild(paasv1beta1.BuildPhasePending, ""))
		send, _ := collect()

		err := svc.FollowBuildLogs(context.Background(), testProject, testEnvID, followBuildName, send)

		require.ErrorIs(t, err, build.ErrLogNotFound)
	})
	t.Run("picks up a Pod that appears while waiting", func(t *testing.T) {
		f := &fakeFollower{logs: map[string]string{"clone": "a\n", "build": "b\n"}}
		c := newClient(t, environment(testProject, true), phasedBuild(paasv1beta1.BuildPhasePending, ""))
		svc := build.NewService(c, build.WithPodLogFollower(f), build.WithFollowPolling(2*time.Millisecond, 2*time.Second))
		go func() {
			time.Sleep(20 * time.Millisecond)
			_ = c.Create(context.Background(), followPod("clone", "build", stateTerminated, stateRunning, corev1.PodRunning))
		}()
		send, got := collect()

		err := svc.FollowBuildLogs(context.Background(), testProject, testEnvID, followBuildName, send)

		require.NoError(t, err)
		require.Equal(t, "==> clone <==\na\n==> build <==\nb\n", got())
	})
	t.Run("without a follower the stream is disabled", func(t *testing.T) {
		svc := build.NewService(newClient(t, environment(testProject, true), phasedBuild(paasv1beta1.BuildPhaseRunning, "")))
		send, _ := collect()

		err := svc.FollowBuildLogs(context.Background(), testProject, testEnvID, followBuildName, send)

		require.ErrorIs(t, err, build.ErrLogsDisabled)
	})
	t.Run("an unknown build is not found", func(t *testing.T) {
		svc := newFollowService(t, &fakeFollower{}, nil)
		send, _ := collect()

		err := svc.FollowBuildLogs(context.Background(), testProject, testEnvID, "bld-bbbbbbbbbb", send)

		require.ErrorIs(t, err, build.ErrBuildNotFound)
	})
}
