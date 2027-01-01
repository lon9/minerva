package admission

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	nodev1 "k8s.io/api/node/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	podSecurityPolicyFile = "require-restricted-pod-security.yaml"
	buildIDLabel          = "paas.dev/build-id"
)

func ptrOf[T any](v T) *T { return &v }

// restrictedContainer satisfies every rule the policy adds on top of baseline.
func restrictedContainer(name string) corev1.Container {
	return corev1.Container{
		Name:  name,
		Image: "example.invalid/app:1",
		SecurityContext: &corev1.SecurityContext{
			RunAsNonRoot:             ptrOf(true),
			AllowPrivilegeEscalation: ptrOf(false),
			Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
			SeccompProfile:           &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
		},
	}
}

// buildKitContainer is the rootless BuildKit build step: the only container
// allowed to escalate and keep SETUID/SETGID.
func buildKitContainer() corev1.Container {
	c := restrictedContainer("build")
	c.SecurityContext.AllowPrivilegeEscalation = ptrOf(true)
	c.SecurityContext.Capabilities.Add = []corev1.Capability{"SETUID", "SETGID"}
	return c
}

func policyPod(name, ns string, labels map[string]string, containers ...corev1.Container) *corev1.Pod {
	g := gvisorClass
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Labels: labels},
		Spec:       corev1.PodSpec{RuntimeClassName: &g, Containers: containers},
	}
}

func setupPodSecurity(t *testing.T) client.Client {
	t.Helper()
	c := startCluster(t)
	// The RuntimeClass admission plugin rejects a Pod naming a class that does not exist.
	require.NoError(t, c.Create(context.Background(), &nodev1.RuntimeClass{ObjectMeta: metav1.ObjectMeta{Name: gvisorClass}, Handler: gvisorClass}))
	require.NoError(t, c.Create(context.Background(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: tenantNS}}))
	require.NoError(t, c.Create(context.Background(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: platformNS}}))
	applyPolicyFile(t, c, podSecurityPolicyFile)
	return c
}

// denied waits for the policy to be enforcing and returns the rejection.
func denied(t *testing.T, c client.Client, mk func(name string) *corev1.Pod) error {
	t.Helper()
	return createEventually(t, c, func(i int) *corev1.Pod { return mk("bad-" + string(rune('a'+i))) }, true)
}

// allowed asserts a Pod passes, after proving the policy is live with a probe
// that must be rejected.
func allowed(t *testing.T, c client.Client, pod *corev1.Pod) {
	t.Helper()
	require.Error(t, denied(t, c, func(name string) *corev1.Pod {
		return policyPod("probe-"+name, tenantNS, nil, corev1.Container{Name: "app", Image: "example.invalid/app:1"})
	}))
	require.NoError(t, c.Create(context.Background(), pod))
}

func TestPodSecurityPolicy_AllowsRestrictedPod(t *testing.T) {
	c := setupPodSecurity(t)

	allowed(t, c, policyPod("ok", tenantNS, nil, restrictedContainer("app")))
}

func TestPodSecurityPolicy_RejectsContainerWithoutSecurityContext(t *testing.T) {
	c := setupPodSecurity(t)

	err := denied(t, c, func(name string) *corev1.Pod {
		return policyPod(name, tenantNS, nil, corev1.Container{Name: "app", Image: "example.invalid/app:1"})
	})

	require.Error(t, err)
}

func TestPodSecurityPolicy_RejectsEachMissingRestrictedRule(t *testing.T) {
	cases := map[string]func(*corev1.SecurityContext){
		"runs as root allowed":       func(sc *corev1.SecurityContext) { sc.RunAsNonRoot = nil },
		"privilege escalation":       func(sc *corev1.SecurityContext) { sc.AllowPrivilegeEscalation = ptrOf(true) },
		"capabilities not dropped":   func(sc *corev1.SecurityContext) { sc.Capabilities = nil },
		"only some capabilities":     func(sc *corev1.SecurityContext) { sc.Capabilities.Drop = []corev1.Capability{"NET_RAW"} },
		"extra capability":           func(sc *corev1.SecurityContext) { sc.Capabilities.Add = []corev1.Capability{"SYS_ADMIN"} },
		"setuid without build label": func(sc *corev1.SecurityContext) { sc.Capabilities.Add = []corev1.Capability{"SETUID"} },
		"no seccomp profile":         func(sc *corev1.SecurityContext) { sc.SeccompProfile = nil },
		"unconfined seccomp": func(sc *corev1.SecurityContext) {
			sc.SeccompProfile = &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeUnconfined}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := setupPodSecurity(t)

			err := denied(t, c, func(podName string) *corev1.Pod {
				ctr := restrictedContainer("app")
				mutate(ctr.SecurityContext)
				return policyPod(podName, tenantNS, nil, ctr)
			})

			require.Error(t, err)
		})
	}
}

func TestPodSecurityPolicy_AppliesToInitContainers(t *testing.T) {
	c := setupPodSecurity(t)

	err := denied(t, c, func(name string) *corev1.Pod {
		pod := policyPod(name, tenantNS, nil, restrictedContainer("app"))
		pod.Spec.InitContainers = []corev1.Container{{Name: "init", Image: "example.invalid/init:1"}}
		return pod
	})

	require.Error(t, err)
}

func TestPodSecurityPolicy_RejectsVolumeTypesOutsideRestricted(t *testing.T) {
	c := setupPodSecurity(t)

	err := denied(t, c, func(name string) *corev1.Pod {
		pod := policyPod(name, tenantNS, nil, restrictedContainer("app"))
		pod.Spec.Volumes = []corev1.Volume{{Name: "nfs", VolumeSource: corev1.VolumeSource{
			NFS: &corev1.NFSVolumeSource{Server: "nfs.invalid", Path: "/"},
		}}}
		return pod
	})

	require.Error(t, err)
}

func TestPodSecurityPolicy_AllowsBuildKitBuildStepOfABuildPod(t *testing.T) {
	c := setupPodSecurity(t)
	labels := map[string]string{buildIDLabel: "build-1"}

	allowed(t, c, policyPod("build-ok", tenantNS, labels, restrictedContainer("clone"), buildKitContainer()))
}

func TestPodSecurityPolicy_BuildExceptionIsLimitedToTheBuildContainer(t *testing.T) {
	c := setupPodSecurity(t)
	labels := map[string]string{buildIDLabel: "build-1"}

	// The escalation exception is per container: a build-labelled Pod's other
	// containers (or a container merely named differently) stay restricted.
	err := denied(t, c, func(name string) *corev1.Pod {
		other := buildKitContainer()
		other.Name = "push"
		return policyPod(name, tenantNS, labels, restrictedContainer("build"), other)
	})

	require.Error(t, err)
}

func TestPodSecurityPolicy_BuildExceptionRequiresTheBuildLabel(t *testing.T) {
	c := setupPodSecurity(t)

	err := denied(t, c, func(name string) *corev1.Pod {
		return policyPod(name, tenantNS, nil, buildKitContainer())
	})

	require.Error(t, err)
}

func TestPodSecurityPolicy_BuildContainerMayOnlyAddSetuidAndSetgid(t *testing.T) {
	c := setupPodSecurity(t)
	labels := map[string]string{buildIDLabel: "build-1"}

	err := denied(t, c, func(name string) *corev1.Pod {
		ctr := buildKitContainer()
		ctr.SecurityContext.Capabilities.Add = []corev1.Capability{"SETUID", "SETGID", "SYS_ADMIN"}
		return policyPod(name, tenantNS, labels, ctr)
	})

	require.Error(t, err)
}

func TestPodSecurityPolicy_BuildContainerStaysNonRootAndUnprivileged(t *testing.T) {
	c := setupPodSecurity(t)
	labels := map[string]string{buildIDLabel: "build-1"}

	err := denied(t, c, func(name string) *corev1.Pod {
		ctr := buildKitContainer()
		ctr.SecurityContext.RunAsNonRoot = nil
		return policyPod(name, tenantNS, labels, ctr)
	})

	require.Error(t, err)
}

func TestPodSecurityPolicy_IgnoresNamespacesOutsideTenantPrefix(t *testing.T) {
	c := setupPodSecurity(t)
	require.Error(t, denied(t, c, func(name string) *corev1.Pod {
		return policyPod(name, tenantNS, nil, corev1.Container{Name: "app", Image: "example.invalid/app:1"})
	}))

	err := c.Create(context.Background(), policyPod("platform", platformNS, nil, corev1.Container{Name: "app", Image: "example.invalid/app:1"}))

	require.NoError(t, err)
}
