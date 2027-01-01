package build_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/services/build"
)

type captureEvents struct {
	mu     sync.Mutex
	events []platformevents.Event
}

func (c *captureEvents) Record(_ context.Context, e platformevents.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
}

func reconcileBuildNotifying(t *testing.T, c client.Client, events platformevents.Recorder) {
	t.Helper()
	r := &build.BuildReconciler{Client: c, Scheme: c.Scheme(), Config: reconcilerConfig(), Notifications: events}
	_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testBuildName})
	require.NoError(t, err)
}

func TestBuildReconciler_notifiesWhenBuildSucceeds(t *testing.T) {
	// Arrange
	events := &captureEvents{}
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	reconcileBuildNotifying(t, c, events)
	ref := "registry.example.test/proj-1/web@" + digest
	setPodStatus(t, c, pushTerminated(ref+"\n"))
	require.Empty(t, events.events, "a Build that is still running sends nothing")

	// Act
	reconcileBuildNotifying(t, c, events)

	// Assert
	require.Len(t, events.events, 1)
	ev := events.events[0]
	require.Equal(t, "build.succeeded", ev.EventType)
	require.Equal(t, platformevents.ScopeProject, ev.Scope)
	require.Equal(t, platformevents.SeverityInfo, ev.Severity)
	require.Equal(t, testProject, ev.ProjectID)
	var payload map[string]string
	require.NoError(t, json.Unmarshal([]byte(ev.Payload), &payload))
	require.Equal(t, testBuildName, payload["build_id"])
	require.Equal(t, testEnvID, payload["environment_id"])
	require.Equal(t, ref, payload["image_ref"])
}

func TestBuildReconciler_notifiesWhenBuildFails(t *testing.T) {
	// Arrange
	events := &captureEvents{}
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	reconcileBuildNotifying(t, c, events)
	setPodStatus(t, c, corev1.PodStatus{Phase: corev1.PodFailed, Reason: "DeadlineExceeded"})

	// Act
	reconcileBuildNotifying(t, c, events)

	// Assert
	require.Len(t, events.events, 1)
	ev := events.events[0]
	require.Equal(t, "build.failed", ev.EventType)
	require.Equal(t, platformevents.SeverityError, ev.Severity)
	var payload map[string]string
	require.NoError(t, json.Unmarshal([]byte(ev.Payload), &payload))
	require.Equal(t, "Timeout", payload["reason"])
	require.NotContains(t, payload, "image_ref")
}

func TestBuildReconciler_doesNotNotifyAgainForFinishedBuild(t *testing.T) {
	// Arrange
	events := &captureEvents{}
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	reconcileBuildNotifying(t, c, events)
	setPodStatus(t, c, corev1.PodStatus{Phase: corev1.PodFailed, Reason: "DeadlineExceeded"})
	reconcileBuildNotifying(t, c, events)

	// Act
	reconcileBuildNotifying(t, c, events)

	// Assert
	require.Len(t, events.events, 1)
}

func TestBuildReconciler_truncatesLongFailureMessage(t *testing.T) {
	// Arrange
	events := &captureEvents{}
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	reconcileBuildNotifying(t, c, events)
	setPodStatus(t, c, corev1.PodStatus{
		Phase: corev1.PodFailed,
		InitContainerStatuses: []corev1.ContainerStatus{{
			Name:  "build",
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1, Reason: strings.Repeat("x", 4096)}},
		}},
	})

	// Act
	reconcileBuildNotifying(t, c, events)

	// Assert
	require.Len(t, events.events, 1)
	var payload map[string]string
	require.NoError(t, json.Unmarshal([]byte(events.events[0].Payload), &payload))
	require.LessOrEqual(t, len(payload["message"]), 512)
}

func TestBuildReconciler_notificationNamesTheApplication(t *testing.T) {
	// Arrange
	events := &captureEvents{}
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	b.Spec.ApplicationRef = "app-1"
	app := &paasv1beta1.Application{Name: "app-1", Namespace: testNS, Labels: map[string]string{paasv1beta1.LabelName: "web"}}
	c := reconcilerClient(t, b, app)
	reconcileBuildNotifying(t, c, events)
	setPodStatus(t, c, pushTerminated("registry.example.test/proj-1/web@"+digest+"\n"))

	// Act
	reconcileBuildNotifying(t, c, events)

	// Assert
	require.Len(t, events.events, 1)
	var payload map[string]string
	require.NoError(t, json.Unmarshal([]byte(events.events[0].Payload), &payload))
	require.Equal(t, "web", payload["name"])
}
