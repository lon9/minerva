package orchestrator

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/workloadspec"
)

const (
	testNS         = "env-e1"
	testAppName    = "app-aaaaaaaaaa"
	testRelName    = "rel-aaaaaaaaaa"
	testImage      = "registry.example.com/p1/web@sha256:abc"
	testGatewayURL = "https://api.minerva.example.com"
)

func testApp() *paasv1beta1.Application {
	return &paasv1beta1.Application{
		Name: testAppName, Namespace: testNS, UID: types.UID("app-uid"), Generation: 3,
		Labels: map[string]string{paasv1beta1.LabelProjectID: "p1", paasv1beta1.LabelEnvironmentID: "e1"},
		Spec:   paasv1beta1.ApplicationSpec{DisplayName: "web", ActiveReleaseRef: testRelName},
	}
}

func testRelease(mutate func(*paasv1beta1.ReleaseSpec)) *paasv1beta1.Release {
	r := &paasv1beta1.Release{
		Name: testRelName, Namespace: testNS,
		Spec: paasv1beta1.ReleaseSpec{
			ApplicationRef: testAppName, BuildRef: "bld-aaaaaaaaaa",
			Container:       paasv1beta1.ContainerSpec{Port: 8080},
			RolloutStrategy: paasv1beta1.RolloutStrategy{Type: paasv1beta1.RolloutRollingUpdate},
		},
	}
	if mutate != nil {
		mutate(&r.Spec)
	}
	return r
}

func TestBuildDeployment_namesAndLabelsAfterTheApplicationAndOwnsIt(t *testing.T) {
	// Act
	d := buildDeployment(testApp(), testRelease(nil), testImage, testAudience, testGatewayURL, nil)

	// Assert
	require.Equal(t, testAppName, d.Name)
	require.Equal(t, testNS, d.Namespace)
	require.Equal(t, "p1", d.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, "e1", d.Labels[paasv1beta1.LabelEnvironmentID])
	require.Equal(t, testAppName, d.Labels[paasv1beta1.LabelApplicationID])
	// Flagger refuses a Deployment whose selector lacks app / name / app.kubernetes.io/name.
	require.Equal(t, map[string]string{"app.kubernetes.io/name": testAppName}, d.Spec.Selector.MatchLabels)
	require.Equal(t, testAppName, d.Spec.Template.Labels["app.kubernetes.io/name"])
	require.Equal(t, testAppName, d.Spec.Template.Labels[paasv1beta1.LabelApplicationID])
	require.Equal(t, testRelName, d.Spec.Template.Labels[paasv1beta1.LabelReleaseID])
	require.Len(t, d.OwnerReferences, 1)
	require.Equal(t, "Application", d.OwnerReferences[0].Kind)
	require.Equal(t, types.UID("app-uid"), d.OwnerReferences[0].UID)
	require.True(t, *d.OwnerReferences[0].Controller)
}

func TestBuildDeployment_labelsPodsWithTheWorkloadIdentityObservabilityCollectsBy(t *testing.T) {
	// Act
	d := buildDeployment(testApp(), testRelease(nil), testImage, testAudience, testGatewayURL, nil)

	// Assert
	for name, labels := range map[string]map[string]string{"deployment": d.Labels, "pod template": d.Spec.Template.Labels} {
		require.Equal(t, paasv1beta1.WorkloadKindApplication, labels[paasv1beta1.LabelWorkloadKind], name)
		require.Equal(t, testAppName, labels[paasv1beta1.LabelWorkloadID], name)
	}
}

func TestBuildDeployment_mapsReleaseContainerToPodTemplate(t *testing.T) {
	rel := testRelease(func(s *paasv1beta1.ReleaseSpec) {
		s.Container = paasv1beta1.ContainerSpec{
			Port: 9090, Command: []string{"/app"}, Args: []string{"--x"},
			Env:            []paasv1beta1.EnvVar{{Name: "A", Value: "1"}},
			ReadinessProbe: &paasv1beta1.ProbeSpec{Type: paasv1beta1.ProbeHTTP, Path: "/ready", InitialDelaySeconds: 2, PeriodSeconds: 5, FailureThreshold: 4},
			LivenessProbe:  &paasv1beta1.ProbeSpec{Type: paasv1beta1.ProbeExec, Command: []string{"true"}},
		}
	})

	d := buildDeployment(testApp(), rel, testImage, testAudience, testGatewayURL, nil)

	c := d.Spec.Template.Spec.Containers[0]
	require.Equal(t, testImage, c.Image)
	require.Equal(t, []string{"/app"}, c.Command)
	require.Equal(t, []string{"--x"}, c.Args)
	require.Equal(t, []corev1.EnvVar{{Name: "A", Value: "1"}}, tenantEnv(c.Env))
	require.Equal(t, int32(9090), c.Ports[0].ContainerPort)
	require.Equal(t, "/ready", c.ReadinessProbe.HTTPGet.Path)
	require.Equal(t, intstr.FromInt32(9090), c.ReadinessProbe.HTTPGet.Port)
	require.Equal(t, int32(2), c.ReadinessProbe.InitialDelaySeconds)
	require.Equal(t, int32(5), c.ReadinessProbe.PeriodSeconds)
	require.Equal(t, int32(4), c.ReadinessProbe.FailureThreshold)
	require.Equal(t, []string{"true"}, c.LivenessProbe.Exec.Command)
}

func TestBuildDeployment_defaultsReadinessToTCPCheckOnThePort(t *testing.T) {
	d := buildDeployment(testApp(), testRelease(nil), testImage, testAudience, testGatewayURL, nil)

	c := d.Spec.Template.Spec.Containers[0]
	require.NotNil(t, c.ReadinessProbe.TCPSocket)
	require.Equal(t, intstr.FromInt32(8080), c.ReadinessProbe.TCPSocket.Port)
	require.Nil(t, c.LivenessProbe)
}

func TestBuildDeployment_appliesFixedIsolationSettings(t *testing.T) {
	d := buildDeployment(testApp(), testRelease(nil), testImage, testAudience, testGatewayURL, nil)

	spec := d.Spec.Template.Spec
	require.Equal(t, "gvisor", *spec.RuntimeClassName)
	require.False(t, *spec.AutomountServiceAccountToken)
	require.True(t, *spec.SecurityContext.RunAsNonRoot)
	require.Equal(t, corev1.SeccompProfileTypeRuntimeDefault, spec.SecurityContext.SeccompProfile.Type)
	sc := spec.Containers[0].SecurityContext
	require.True(t, *sc.RunAsNonRoot)
	require.False(t, *sc.AllowPrivilegeEscalation)
	require.Equal(t, []corev1.Capability{"ALL"}, sc.Capabilities.Drop)
	require.Equal(t, corev1.SeccompProfileTypeRuntimeDefault, sc.SeccompProfile.Type)
}

func TestBuildDeployment_drainsBeforeSIGTERMSoTraefikStopsRoutingToTheOldPod(t *testing.T) {
	d := buildDeployment(testApp(), testRelease(nil), testImage, testAudience, testGatewayURL, nil)

	spec := d.Spec.Template.Spec
	preStop := spec.Containers[0].Lifecycle.PreStop
	require.NotNil(t, preStop.Sleep, "a native sleep action works in images with no shell")
	require.Equal(t, int64(preStopDrainSeconds), preStop.Sleep.Seconds)
	require.Greater(t, *spec.TerminationGracePeriodSeconds, preStop.Sleep.Seconds,
		"the grace period must cover the drain plus the app's own shutdown")
}

func TestBuildDeployment_appliesApplicationResources(t *testing.T) {
	app := testApp()
	app.Spec.Resources = &paasv1beta1.ResourceSpec{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m")},
		Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("256Mi")},
	}

	d := buildDeployment(app, testRelease(nil), testImage, testAudience, testGatewayURL, nil)

	res := d.Spec.Template.Spec.Containers[0].Resources
	require.Equal(t, resource.MustParse("100m"), res.Requests[corev1.ResourceCPU])
	require.Equal(t, resource.MustParse("256Mi"), res.Limits[corev1.ResourceMemory])
}

func TestBuildDeployment_initialReplicasFollowScalingMinimum(t *testing.T) {
	withScaling := testApp()
	withScaling.Spec.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 3, MaxReplicas: 6}

	require.Equal(t, int32(3), *buildDeployment(withScaling, testRelease(nil), testImage, testAudience, testGatewayURL, nil).Spec.Replicas)
	require.Equal(t, int32(1), *buildDeployment(testApp(), testRelease(nil), testImage, testAudience, testGatewayURL, nil).Spec.Replicas)
}

func TestBuildService_routesToTheContainerPortOfTheApplicationPods(t *testing.T) {
	s := buildService(testApp(), testRelease(func(s *paasv1beta1.ReleaseSpec) { s.Container.Port = 9090 }))

	require.Equal(t, testAppName, s.Name)
	require.Equal(t, map[string]string{"app.kubernetes.io/name": testAppName}, s.Spec.Selector)
	require.Equal(t, "http", s.Spec.Ports[0].Name)
	require.Equal(t, int32(9090), s.Spec.Ports[0].Port)
	require.Equal(t, intstr.FromInt32(9090), s.Spec.Ports[0].TargetPort)
	require.Equal(t, "app-uid", string(s.OwnerReferences[0].UID))
}

func TestBuildHPA_isNilWithoutScalingPolicy(t *testing.T) {
	require.Nil(t, buildHPA(testApp()))
}

func TestBuildHPA_targetsTheDeploymentWithPolicyDefaults(t *testing.T) {
	app := testApp()
	app.Spec.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 2, MaxReplicas: 5}

	h := buildHPA(app)

	require.Equal(t, testAppName, h.Name)
	require.Equal(t, autoscalingv2.CrossVersionObjectReference{APIVersion: "apps/v1", Kind: "Deployment", Name: testAppName}, h.Spec.ScaleTargetRef)
	require.Equal(t, int32(2), *h.Spec.MinReplicas)
	require.Equal(t, int32(5), h.Spec.MaxReplicas)
	require.Equal(t, corev1.ResourceCPU, h.Spec.Metrics[0].Resource.Name)
	require.Equal(t, defaultTargetUtilization, *h.Spec.Metrics[0].Resource.Target.AverageUtilization)
}

func TestBuildHPA_usesTheRequestedMetricAndUtilization(t *testing.T) {
	app := testApp()
	app.Spec.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 2, Metric: paasv1beta1.ScalingMetricMemory, TargetUtilization: 65}

	h := buildHPA(app)

	require.Equal(t, corev1.ResourceMemory, h.Spec.Metrics[0].Resource.Name)
	require.Equal(t, int32(65), *h.Spec.Metrics[0].Resource.Target.AverageUtilization)
}

func TestBuildCanary_mapsCanaryStepsToStepWeightsWithoutAnalysisMetricsByDefault(t *testing.T) {
	rel := testRelease(func(s *paasv1beta1.ReleaseSpec) {
		s.RolloutStrategy = paasv1beta1.RolloutStrategy{Type: paasv1beta1.RolloutCanary, CanarySteps: []paasv1beta1.CanaryStep{{Weight: 10}, {Weight: 50}}}
	})

	c, err := buildCanary(testApp(), rel, false)

	require.NoError(t, err)
	require.Equal(t, "flagger.app/v1beta1", c.GetAPIVersion())
	require.Equal(t, "Canary", c.GetKind())
	require.Equal(t, testAppName, c.GetName())
	require.Equal(t, testNS, c.GetNamespace())
	require.Equal(t, "Application", c.GetOwnerReferences()[0].Kind)
	provider, _, _ := unstructuredString(c, "spec", "provider")
	require.Equal(t, "traefik", provider)
	target, _, _ := unstructuredString(c, "spec", "targetRef", "name")
	require.Equal(t, testAppName, target)
	weights, _, _ := unstructuredSlice(c, "spec", "analysis", "stepWeights")
	require.Equal(t, []any{int64(10), int64(50)}, weights)
	_, hasMetrics, _ := unstructuredSlice(c, "spec", "analysis", "metrics")
	require.False(t, hasMetrics, "analysis is off unless the Release enables it")
	skip, _, _ := unstructuredBool(c, "spec", "skipAnalysis")
	require.False(t, skip)
	port, _, _ := unstructuredInt(c, "spec", "service", "port")
	require.Equal(t, int64(8080), port)
}

func TestBuildCanary_enabledAnalysisUsesThePlatformDefaultMetrics(t *testing.T) {
	rel := testRelease(func(s *paasv1beta1.ReleaseSpec) {
		s.RolloutStrategy = paasv1beta1.RolloutStrategy{
			Type: paasv1beta1.RolloutCanary, CanarySteps: []paasv1beta1.CanaryStep{{Weight: 20}},
			Analysis: &paasv1beta1.RolloutAnalysis{Enabled: true, Profile: "default"},
		}
	})

	c, err := buildCanary(testApp(), rel, false)

	require.NoError(t, err)
	metrics, found, _ := unstructuredSlice(c, "spec", "analysis", "metrics")
	require.True(t, found)
	names := []string{}
	for _, m := range metrics {
		names = append(names, m.(map[string]any)["name"].(string))
	}
	require.ElementsMatch(t, []string{"error-rate", "latency-p99"}, names)
}

func TestBuildCanary_metricsReferencePlatformOwnedTemplates(t *testing.T) {
	// Arrange
	rel := testRelease(func(s *paasv1beta1.ReleaseSpec) {
		s.RolloutStrategy = paasv1beta1.RolloutStrategy{
			Type: paasv1beta1.RolloutCanary, CanarySteps: []paasv1beta1.CanaryStep{{Weight: 20}},
			Analysis: &paasv1beta1.RolloutAnalysis{Enabled: true},
		}
	})

	// Act
	c, err := buildCanary(testApp(), rel, false)

	// Assert
	require.NoError(t, err)
	metrics, _, _ := unstructuredSlice(c, "spec", "analysis", "metrics")
	for _, m := range metrics {
		metric := m.(map[string]any)
		ref := metric["templateRef"].(map[string]any)
		require.Equal(t, metric["name"], ref["name"])
		require.Equal(t, platformMetricTemplateNamespace, ref["namespace"],
			"templates live in the platform namespace so tenants cannot shadow them")
		_, hasQuery := metric["query"]
		require.False(t, hasQuery, "the Canary never carries PromQL")
	}
}

func TestBuildCanary_emptyProfileMeansDefaultAndUnknownProfileIsRefused(t *testing.T) {
	mk := func(profile string) *paasv1beta1.Release {
		return testRelease(func(s *paasv1beta1.ReleaseSpec) {
			s.RolloutStrategy = paasv1beta1.RolloutStrategy{
				Type: paasv1beta1.RolloutCanary, CanarySteps: []paasv1beta1.CanaryStep{{Weight: 20}},
				Analysis: &paasv1beta1.RolloutAnalysis{Enabled: true, Profile: profile},
			}
		})
	}

	_, err := buildCanary(testApp(), mk(""), false)
	require.NoError(t, err)

	_, err = buildCanary(testApp(), mk("custom"), false)
	require.ErrorIs(t, err, errUnknownAnalysisProfile)
}

func TestBuildCanary_wiresTheHPAAndSkipAnalysis(t *testing.T) {
	app := testApp()
	app.Spec.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 3}
	rel := testRelease(func(s *paasv1beta1.ReleaseSpec) {
		s.RolloutStrategy = paasv1beta1.RolloutStrategy{Type: paasv1beta1.RolloutCanary, CanarySteps: []paasv1beta1.CanaryStep{{Weight: 50}}}
	})

	c, err := buildCanary(app, rel, true)

	require.NoError(t, err)
	hpa, _, _ := unstructuredString(c, "spec", "autoscalerRef", "name")
	require.Equal(t, testAppName, hpa)
	skip, _, _ := unstructuredBool(c, "spec", "skipAnalysis")
	require.True(t, skip)
}

func TestBuildDeployment_mountsOnlyAPlatformAudienceProjectedToken(t *testing.T) {
	d := buildDeployment(testApp(), testRelease(nil), testImage, testAudience, testGatewayURL, nil)

	spec := d.Spec.Template.Spec
	require.Equal(t, testAppName, spec.ServiceAccountName)
	require.False(t, *spec.AutomountServiceAccountToken)
	require.Len(t, spec.Volumes, 1)
	src := spec.Volumes[0].Projected.Sources
	require.Len(t, src, 1)
	require.Equal(t, testAudience, src[0].ServiceAccountToken.Audience)
	require.Equal(t, int64(workloadTokenExpirationSeconds), *src[0].ServiceAccountToken.ExpirationSeconds)
	mounts := spec.Containers[0].VolumeMounts
	require.Len(t, mounts, 1)
	require.Equal(t, spec.Volumes[0].Name, mounts[0].Name)
	require.Equal(t, workloadTokenMountPath, mounts[0].MountPath)
	require.True(t, mounts[0].ReadOnly)
}

func TestBuildServiceAccount_isNamedAfterTheApplicationAndOwnedByIt(t *testing.T) {
	sa := buildServiceAccount(testApp())

	require.Equal(t, testAppName, sa.Name)
	require.Equal(t, testNS, sa.Namespace)
	require.False(t, *sa.AutomountServiceAccountToken)
	require.True(t, *sa.OwnerReferences[0].Controller)
}

func testConfigRevision(mutate func(*paasv1beta1.ConfigRevisionSpec)) *paasv1beta1.ConfigRevision {
	c := &paasv1beta1.ConfigRevision{
		Name: "settings-3", Namespace: testNS,
		Spec: paasv1beta1.ConfigRevisionSpec{ConfigName: "settings", Revision: 3},
	}
	if mutate != nil {
		mutate(&c.Spec)
	}
	return c
}

func TestBuildDeployment_expandsConfigRevisionDataIntoEnvInKeyOrder(t *testing.T) {
	cfg := testConfigRevision(func(s *paasv1beta1.ConfigRevisionSpec) {
		s.Data = map[string]string{"B": "2", "A": "1"}
	})

	d := buildDeployment(testApp(), testRelease(nil), testImage, testAudience, testGatewayURL, cfg)

	require.Equal(t, []corev1.EnvVar{{Name: "A", Value: "1"}, {Name: "B", Value: "2"}},
		tenantEnv(d.Spec.Template.Spec.Containers[0].Env))
}

func TestBuildDeployment_releaseEnvWinsOverConfigRevisionData(t *testing.T) {
	rel := testRelease(func(s *paasv1beta1.ReleaseSpec) {
		s.Container.Env = []paasv1beta1.EnvVar{{Name: "A", Value: "from-release"}}
	})
	cfg := testConfigRevision(func(s *paasv1beta1.ConfigRevisionSpec) {
		s.Data = map[string]string{"A": "from-config", "B": "2"}
	})

	d := buildDeployment(testApp(), rel, testImage, testAudience, testGatewayURL, cfg)

	require.Equal(t, []corev1.EnvVar{{Name: "B", Value: "2"}, {Name: "A", Value: "from-release"}},
		tenantEnv(d.Spec.Template.Spec.Containers[0].Env))
}

func TestBuildDeployment_mountsConfigRevisionSecretAsEnvFrom(t *testing.T) {
	cfg := testConfigRevision(func(s *paasv1beta1.ConfigRevisionSpec) {
		s.SecretName = "cfg-settings-3"
		s.SecretRefs = []paasv1beta1.SecretRef{{Name: "TOKEN", Secret: "token", Version: 1}}
	})

	d := buildDeployment(testApp(), testRelease(nil), testImage, testAudience, testGatewayURL, cfg)

	require.Equal(t, []corev1.EnvFromSource{{SecretRef: &corev1.SecretEnvSource{
		Name: "cfg-settings-3",
	}}}, d.Spec.Template.Spec.Containers[0].EnvFrom)
}

func TestBuildDeployment_withoutConfigRevisionHasNoEnvFrom(t *testing.T) {
	d := buildDeployment(testApp(), testRelease(nil), testImage, testAudience, testGatewayURL, nil)

	require.Empty(t, d.Spec.Template.Spec.Containers[0].EnvFrom)
}

func workerApp() *paasv1beta1.Application {
	a := testApp()
	a.Spec.Kind = paasv1beta1.ApplicationKindWorker
	return a
}

func workerRelease(mutate func(*paasv1beta1.ReleaseSpec)) *paasv1beta1.Release {
	return testRelease(func(s *paasv1beta1.ReleaseSpec) {
		s.Container = paasv1beta1.ContainerSpec{Command: []string{"consume"}}
		if mutate != nil {
			mutate(s)
		}
	})
}

func TestBuildDeployment_workerExposesNoPortAndHasNoDefaultReadinessProbe(t *testing.T) {
	// Arrange
	app, rel := workerApp(), workerRelease(nil)

	// Act
	c := buildDeployment(app, rel, testImage, "aud", testGatewayURL, nil).Spec.Template.Spec.Containers[0]

	// Assert
	require.Empty(t, c.Ports)
	require.Nil(t, c.ReadinessProbe)
	require.Nil(t, c.LivenessProbe)
	require.Equal(t, []string{"consume"}, c.Command)
}

func TestBuildDeployment_workerWithAPortExposesItAndDefaultsToATCPReadinessProbe(t *testing.T) {
	// Arrange (ADR-0177)
	rel := workerRelease(func(s *paasv1beta1.ReleaseSpec) { s.Container.Port = 5432 })

	// Act
	c := buildDeployment(workerApp(), rel, testImage, "aud", testGatewayURL, nil).Spec.Template.Spec.Containers[0]

	// Assert
	require.Equal(t, []corev1.ContainerPort{{ContainerPort: 5432, Protocol: corev1.ProtocolTCP}}, c.Ports)
	require.NotNil(t, c.ReadinessProbe)
	require.Equal(t, int32(5432), c.ReadinessProbe.TCPSocket.Port.IntVal)
}

func TestBuildService_workerWithAPortIsClusterIPOnly(t *testing.T) {
	rel := workerRelease(func(s *paasv1beta1.ReleaseSpec) { s.Container.Port = 5432 })

	svc := buildService(workerApp(), rel)

	require.Empty(t, svc.Spec.Type, "ClusterIP is the default")
	require.Len(t, svc.Spec.Ports, 1)
	require.Equal(t, int32(5432), svc.Spec.Ports[0].Port)
	require.Equal(t, corev1.ProtocolTCP, svc.Spec.Ports[0].Protocol)
	require.Equal(t, "tcp", svc.Spec.Ports[0].Name, "a worker's port is not known to speak HTTP")
}

func TestBuildDeployment_workerKeepsAnExecReadinessProbe(t *testing.T) {
	rel := workerRelease(func(s *paasv1beta1.ReleaseSpec) {
		s.Container.ReadinessProbe = &paasv1beta1.ProbeSpec{Type: paasv1beta1.ProbeExec, Command: []string{"cat", "/tmp/ready"}}
	})

	c := buildDeployment(workerApp(), rel, testImage, "aud", testGatewayURL, nil).Spec.Template.Spec.Containers[0]

	require.NotNil(t, c.ReadinessProbe)
	require.Equal(t, []string{"cat", "/tmp/ready"}, c.ReadinessProbe.Exec.Command)
}

// Hydra accepts a projected token's jti once, and a workload refreshes its
// access token shortly before that expires. The kubelet rotates the projected
// token at 80% of its lifetime, so it has to be rotated before the access
// token needs refreshing, or the refresh finds a spent projected token.
func TestWorkloadTokenExpiration_rotatesBeforeTheAccessTokenNeedsRefreshing(t *testing.T) {
	const (
		kubeletRotationFraction = 0.8
		sdkRefreshMargin        = time.Minute      // sdk/go/auth workloadRefreshMargin
		kubeletSyncSlack        = 30 * time.Second // the kubelet notices a rotation due only on its next sync
	)
	data, err := os.ReadFile("../../deploy/dev/compose/hydra/hydra.yml")
	require.NoError(t, err)
	var cfg struct {
		TTL struct {
			AccessToken string `yaml:"access_token"`
		} `yaml:"ttl"`
	}
	require.NoError(t, yaml.Unmarshal(data, &cfg))
	accessTTL, err := time.ParseDuration(cfg.TTL.AccessToken)
	require.NoError(t, err)

	rotation := time.Duration(kubeletRotationFraction * float64(workloadTokenExpirationSeconds) * float64(time.Second))

	require.LessOrEqual(t, rotation+kubeletSyncSlack, accessTTL-sdkRefreshMargin,
		"projected token rotates at %s but the access token is refreshed at %s", rotation, accessTTL-sdkRefreshMargin)
}

func TestBuildDeployment_expandsDatabaseRefsIntoSecretKeyRefEnv(t *testing.T) {
	// Arrange
	cfg := testConfigRevision(func(s *paasv1beta1.ConfigRevisionSpec) {
		s.DatabaseRefs = []paasv1beta1.DatabaseRef{
			{Name: "DATABASE_URL", DatabaseID: "db-0000000001", Key: paasv1beta1.DatabaseKeyURI},
			{Name: "DB_USER", DatabaseID: "db-0000000001", Key: paasv1beta1.DatabaseKeyUser},
			{Name: "DB_CA", DatabaseID: "db-0000000001", Key: paasv1beta1.DatabaseKeyCACert},
		}
	})
	secretKey := func(name, key string) corev1.EnvVarSource {
		return corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
			Name: name, Key: key,
		}}
	}

	// Act
	d := buildDeployment(testApp(), testRelease(nil), testImage, testAudience, testGatewayURL, cfg)

	// Assert
	uri, user, ca := secretKey("db-0000000001-app", "uri"), secretKey("db-0000000001-app", "username"), secretKey("db-0000000001-ca", "ca.crt")
	require.Equal(t, []corev1.EnvVar{
		{Name: "DATABASE_URL", ValueFrom: &uri},
		{Name: "DB_CA", ValueFrom: &ca},
		{Name: "DB_USER", ValueFrom: &user},
	}, tenantEnv(d.Spec.Template.Spec.Containers[0].Env))
}

func TestBuildDeployment_releaseEnvWinsOverDatabaseRef(t *testing.T) {
	// Arrange
	rel := testRelease(func(s *paasv1beta1.ReleaseSpec) {
		s.Container.Env = []paasv1beta1.EnvVar{{Name: "DATABASE_URL", Value: "from-release"}}
	})
	cfg := testConfigRevision(func(s *paasv1beta1.ConfigRevisionSpec) {
		s.DatabaseRefs = []paasv1beta1.DatabaseRef{{Name: "DATABASE_URL", DatabaseID: "db-0000000001", Key: paasv1beta1.DatabaseKeyURI}}
	})

	// Act
	d := buildDeployment(testApp(), rel, testImage, testAudience, testGatewayURL, cfg)

	// Assert
	require.Equal(t, []corev1.EnvVar{{Name: "DATABASE_URL", Value: "from-release"}}, tenantEnv(d.Spec.Template.Spec.Containers[0].Env))
}

// tenantEnv drops the variables the platform injects, leaving what the Release
// and ConfigRevision contributed.
func tenantEnv(env []corev1.EnvVar) []corev1.EnvVar {
	var out []corev1.EnvVar
	for _, e := range env {
		if !workloadspec.IsReservedEnvName(e.Name) {
			out = append(out, e)
		}
	}
	return out
}

func containerEnvValue(t *testing.T, env []corev1.EnvVar, name string) string {
	t.Helper()
	for _, e := range env {
		if e.Name == name {
			return e.Value
		}
	}
	t.Fatalf("env %s not found in %v", name, env)
	return ""
}

func TestBuildDeployment_injectsThePlatformEnvironment(t *testing.T) {
	// Arrange
	app := testApp()

	// Act
	c := buildDeployment(app, testRelease(nil), testImage, testAudience, testGatewayURL, nil).Spec.Template.Spec.Containers[0]

	// Assert
	require.Equal(t, testGatewayURL, containerEnvValue(t, c.Env, "MINERVA_API_URL"))
	require.Equal(t, "p1", containerEnvValue(t, c.Env, "MINERVA_PROJECT_ID"))
	require.Equal(t, "e1", containerEnvValue(t, c.Env, "MINERVA_ENVIRONMENT_ID"))
}

func TestBuildDeployment_platformEnvironmentComesBeforeTenantEnv(t *testing.T) {
	rel := testRelease(func(s *paasv1beta1.ReleaseSpec) {
		s.Container.Env = []paasv1beta1.EnvVar{{Name: "TARGET_PROJECT_ID", Value: "p2"}}
	})

	c := buildDeployment(testApp(), rel, testImage, testAudience, testGatewayURL, nil).Spec.Template.Spec.Containers[0]

	require.Equal(t, "MINERVA_API_URL", c.Env[0].Name)
	require.Equal(t, "p2", containerEnvValue(t, c.Env, "TARGET_PROJECT_ID"))
}

func TestBuildDeployment_expandsKVRefsIntoSecretKeyRefEnvOnTheConnectionSecret(t *testing.T) {
	// Arrange
	cfg := testConfigRevision(func(s *paasv1beta1.ConfigRevisionSpec) {
		s.DatabaseRefs = []paasv1beta1.DatabaseRef{{Name: "DATABASE_URL", DatabaseID: "db-0000000001", Key: paasv1beta1.DatabaseKeyURI}}
		s.KVRefs = []paasv1beta1.KVRef{
			{Name: "REDIS_URL", KVID: "kv-0000000001", Key: paasv1beta1.KVKeyURI},
			{Name: "REDIS_CA", KVID: "kv-0000000001", Key: paasv1beta1.KVKeyCACert},
		}
	})
	ref := func(secret, key string) *corev1.EnvVarSource {
		return &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{Name: secret, Key: key}}
	}

	// Act
	d := buildDeployment(testApp(), testRelease(nil), testImage, testAudience, testGatewayURL, cfg)

	// Assert: the value is read from the KVStore's own connection Secret, never copied.
	require.Equal(t, []corev1.EnvVar{
		{Name: "DATABASE_URL", ValueFrom: ref("db-0000000001-app", "uri")},
		{Name: "REDIS_CA", ValueFrom: ref("kv-0000000001-conn", "ca.crt")},
		{Name: "REDIS_URL", ValueFrom: ref("kv-0000000001-conn", "uri")},
	}, tenantEnv(d.Spec.Template.Spec.Containers[0].Env))
}

func TestBuildDeployment_releaseEnvWinsOverKVRef(t *testing.T) {
	// Arrange
	rel := testRelease(func(s *paasv1beta1.ReleaseSpec) {
		s.Container.Env = []paasv1beta1.EnvVar{{Name: "REDIS_URL", Value: "from-release"}}
	})
	cfg := testConfigRevision(func(s *paasv1beta1.ConfigRevisionSpec) {
		s.KVRefs = []paasv1beta1.KVRef{{Name: "REDIS_URL", KVID: "kv-0000000001", Key: paasv1beta1.KVKeyURI}}
	})

	// Act
	d := buildDeployment(testApp(), rel, testImage, testAudience, testGatewayURL, cfg)

	// Assert
	require.Equal(t, []corev1.EnvVar{{Name: "REDIS_URL", Value: "from-release"}}, tenantEnv(d.Spec.Template.Spec.Containers[0].Env))
}

func appWithMounts(mounts ...paasv1beta1.VolumeMount) *paasv1beta1.Application {
	app := testApp()
	app.Spec.Volumes = mounts
	return app
}

func TestBuildDeployment_withoutVolumesAddsNoVolumeFieldsAndKeepsTheDefaultStrategy(t *testing.T) {
	d := buildDeployment(testApp(), testRelease(nil), testImage, "aud", testGatewayURL, nil)

	require.Empty(t, d.Spec.Strategy.Type, "the Deployment default (rolling) applies")
	require.Nil(t, d.Spec.Template.Spec.SecurityContext.FSGroup)
	require.Len(t, d.Spec.Template.Spec.Volumes, 1, "only the workload identity token")
}

func TestBuildDeployment_mountsEachVolumeFromItsClaim(t *testing.T) {
	// Arrange
	app := appWithMounts(
		paasv1beta1.VolumeMount{VolumeRef: "vol-aaaaaaaaaa", MountPath: "/data"},
		paasv1beta1.VolumeMount{VolumeRef: "vol-bbbbbbbbbb", MountPath: "/uploads"})

	// Act
	d := buildDeployment(app, testRelease(nil), testImage, "aud", testGatewayURL, nil)

	// Assert
	pod := d.Spec.Template.Spec
	var claims []string
	for _, v := range pod.Volumes {
		if v.PersistentVolumeClaim != nil {
			require.False(t, v.PersistentVolumeClaim.ReadOnly)
			claims = append(claims, v.Name+"="+v.PersistentVolumeClaim.ClaimName)
		}
	}
	require.ElementsMatch(t, []string{"vol-aaaaaaaaaa=vol-aaaaaaaaaa", "vol-bbbbbbbbbb=vol-bbbbbbbbbb"}, claims)
	var mounts []string
	for _, m := range pod.Containers[0].VolumeMounts {
		mounts = append(mounts, m.Name+":"+m.MountPath)
	}
	require.Contains(t, mounts, "vol-aaaaaaaaaa:/data")
	require.Contains(t, mounts, "vol-bbbbbbbbbb:/uploads")
}

func TestBuildDeployment_aVolumeForcesRecreateAndAGroupThatCanWriteIt(t *testing.T) {
	// A ReadWriteOnce claim has one holder, so the old Pod must go before the new one starts;
	// the container is non-root, so the group of the mount is what lets it write.
	app := appWithMounts(paasv1beta1.VolumeMount{VolumeRef: "vol-aaaaaaaaaa", MountPath: "/data"})

	d := buildDeployment(app, testRelease(nil), testImage, "aud", testGatewayURL, nil)

	require.Equal(t, appsv1.RecreateDeploymentStrategyType, d.Spec.Strategy.Type)
	require.Equal(t, int64(volumeFSGroup), *d.Spec.Template.Spec.SecurityContext.FSGroup)
	require.Equal(t, corev1.FSGroupChangeOnRootMismatch, *d.Spec.Template.Spec.SecurityContext.FSGroupChangePolicy)
}

func TestBuildDeployment_aSuspendedApplicationKeepsItsVolumesMounted(t *testing.T) {
	// Resuming must reconnect the same Volume (ADR-0086).
	app := appWithMounts(paasv1beta1.VolumeMount{VolumeRef: "vol-aaaaaaaaaa", MountPath: "/data"})
	app.Spec.Suspended = true

	d := buildDeployment(app, testRelease(nil), testImage, "aud", testGatewayURL, nil)

	require.Zero(t, *d.Spec.Replicas)
	var paths []string
	for _, m := range d.Spec.Template.Spec.Containers[0].VolumeMounts {
		paths = append(paths, m.MountPath)
	}
	require.Contains(t, paths, "/data")
}

// ADR-0191: several replicas may share a ReadWriteMany Volume, and a new version still replaces all of them.
func TestBuildDeployment_sharedVolumesRunSeveralReplicasWithRecreate(t *testing.T) {
	app := appWithMounts(paasv1beta1.VolumeMount{VolumeRef: "vol-aaaaaaaaaa", MountPath: "/repo", AccessMode: paasv1beta1.VolumeAccessModeReadWriteMany})
	app.Spec.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 2, MaxReplicas: 2}

	d := buildDeployment(app, testRelease(nil), testImage, "aud", testGatewayURL, nil)

	require.Equal(t, int32(2), *d.Spec.Replicas)
	require.Equal(t, appsv1.RecreateDeploymentStrategyType, d.Spec.Strategy.Type)
}
