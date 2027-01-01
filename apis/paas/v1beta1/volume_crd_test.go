package v1beta1_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func newVolume(mutate func(*paasv1beta1.VolumeSpec)) *paasv1beta1.Volume {
	v := &paasv1beta1.Volume{
		Name: "vol-abcdefghij", Namespace: "default",
		Spec: paasv1beta1.VolumeSpec{
			Name:               "uploads",
			DisplayName:        "uploads",
			SizeGB:             10,
			DeletionProtection: true,
		},
	}
	if mutate != nil {
		mutate(&v.Spec)
	}
	return v
}

func TestVolumeCRD_acceptsAValidVolume(t *testing.T) {
	c := startCRDEnvtest(t)

	require.NoError(t, c.Create(context.Background(), newVolume(nil)))
}

func TestVolumeCRD_deletionProtectionDefaultsToTrueWhenOmitted(t *testing.T) {
	// Arrange: a client that never sends the field
	c := startCRDEnvtest(t)
	raw := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": paasv1beta1.GroupVersion.String(),
		"kind":       "Volume",
		"metadata":   map[string]any{"name": "vol-rawrawraw1", "namespace": "default"},
		"spec":       map[string]any{"name": "uploads", "displayName": "uploads", "sizeGB": int64(5)},
	}}

	// Act
	require.NoError(t, c.Create(context.Background(), raw))

	// Assert
	var got paasv1beta1.Volume
	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(raw), &got))
	require.True(t, got.Spec.DeletionProtection)
}

func TestVolumeCRD_deletionProtectionFalseIsKept(t *testing.T) {
	c := startCRDEnvtest(t)
	v := newVolume(func(s *paasv1beta1.VolumeSpec) { s.DeletionProtection = false })

	require.NoError(t, c.Create(context.Background(), v))

	var got paasv1beta1.Volume
	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(v), &got))
	require.False(t, got.Spec.DeletionProtection)
}

func TestVolumeCRD_rejectsInvalidSpecs(t *testing.T) {
	cases := map[string]func(*paasv1beta1.VolumeSpec){
		"zero size":         func(s *paasv1beta1.VolumeSpec) { s.SizeGB = 0 },
		"negative size":     func(s *paasv1beta1.VolumeSpec) { s.SizeGB = -1 },
		"uppercase name":    func(s *paasv1beta1.VolumeSpec) { s.Name = "Uploads" },
		"name over 40":      func(s *paasv1beta1.VolumeSpec) { s.Name = "a123456789012345678901234567890123456789x" },
		"empty displayName": func(s *paasv1beta1.VolumeSpec) { s.DisplayName = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := startCRDEnvtest(t)

			err := c.Create(context.Background(), newVolume(mutate))

			require.Error(t, err)
		})
	}
}

func TestVolumeCRD_sizeCanOnlyGrow(t *testing.T) {
	c := startCRDEnvtest(t)
	v := newVolume(nil)
	require.NoError(t, c.Create(context.Background(), v))

	v.Spec.SizeGB = 20
	require.NoError(t, c.Update(context.Background(), v), "growing is allowed")

	v.Spec.SizeGB = 15
	err := c.Update(context.Background(), v)
	require.Error(t, err, "shrinking is refused")
	require.Contains(t, err.Error(), "can only grow")
}

func TestVolumeCRD_nameIsImmutable(t *testing.T) {
	c := startCRDEnvtest(t)
	v := newVolume(nil)
	require.NoError(t, c.Create(context.Background(), v))

	v.Spec.Name = "renamed"
	err := c.Update(context.Background(), v)

	require.Error(t, err)
	require.Contains(t, err.Error(), "name is immutable")
}

func TestVolumeCRD_storageClassIsNotATenantField(t *testing.T) {
	// The platform has one StorageClass (ADR-0176); a tenant must not pick one.
	c := startCRDEnvtest(t)
	raw := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": paasv1beta1.GroupVersion.String(),
		"kind":       "Volume",
		"metadata":   map[string]any{"name": "vol-rawrawraw2", "namespace": "default"},
		"spec": map[string]any{
			"name": "uploads", "displayName": "uploads", "sizeGB": int64(5), "storageClass": "fast",
		},
	}}

	require.NoError(t, c.Create(context.Background(), raw)) // unknown fields are pruned, not stored

	var got unstructured.Unstructured
	got.SetGroupVersionKind(raw.GroupVersionKind())
	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(raw), &got))
	_, found, _ := unstructured.NestedString(got.Object, "spec", "storageClass")
	require.False(t, found)
}

func appWithVolumes(scaling *paasv1beta1.ScalingPolicy, mounts ...paasv1beta1.VolumeMount) *paasv1beta1.Application {
	app := newApplication(scaling)
	app.Spec.Volumes = mounts
	return app
}

func TestApplicationCRD_acceptsAVolumeMount(t *testing.T) {
	c := startCRDEnvtest(t)

	err := c.Create(context.Background(), appWithVolumes(nil, paasv1beta1.VolumeMount{VolumeRef: "vol-abcdefghij", MountPath: "/data"}))

	require.NoError(t, err)
}

func TestApplicationCRD_rejectsAnUnsafeOrRepeatedMount(t *testing.T) {
	m := func(path string) paasv1beta1.VolumeMount {
		return paasv1beta1.VolumeMount{VolumeRef: "vol-abcdefghij", MountPath: path}
	}
	cases := map[string][]paasv1beta1.VolumeMount{
		"relative path":     {m("data")},
		"root":              {m("/")},
		"proc":              {m("/proc")},
		"under sys":         {m("/sys/fs")},
		"dev":               {m("/dev")},
		"under etc":         {m("/etc/ssl")},
		"etc with a slash":  {m("/etc/")},
		"var run":           {m("/var/run")},
		"dot dot":           {m("/data/../etc")},
		"double slash":      {m("//etc")},
		"same path twice":   {m("/data"), {VolumeRef: "vol-bbbbbbbbbb", MountPath: "/data"}},
		"same volume twice": {m("/a"), m("/b")},
		"empty volume ref":  {{VolumeRef: "", MountPath: "/data"}},
	}
	for name, mounts := range cases {
		t.Run(name, func(t *testing.T) {
			c := startCRDEnvtest(t)

			err := c.Create(context.Background(), appWithVolumes(nil, mounts...))

			require.Error(t, err)
		})
	}
}

func TestApplicationCRD_aVolumeLimitsTheApplicationToOneReplica(t *testing.T) {
	// A ReadWriteOnce volume can be held by one Pod at a time (ADR-0176).
	mount := paasv1beta1.VolumeMount{VolumeRef: "vol-abcdefghij", MountPath: "/data"}
	cases := map[string]struct {
		scaling *paasv1beta1.ScalingPolicy
		wantErr bool
	}{
		"no scaling policy":    {nil, false},
		"exactly one replica":  {&paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 1}, false},
		"autoscaling to three": {&paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 3}, true},
		"two fixed replicas":   {&paasv1beta1.ScalingPolicy{MinReplicas: 2, MaxReplicas: 2}, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := startCRDEnvtest(t)

			err := c.Create(context.Background(), appWithVolumes(tc.scaling, mount))

			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestApplicationCRD_scalingOutIsRefusedOnceAVolumeIsMounted(t *testing.T) {
	c := startCRDEnvtest(t)
	app := appWithVolumes(nil, paasv1beta1.VolumeMount{VolumeRef: "vol-abcdefghij", MountPath: "/data"})
	require.NoError(t, c.Create(context.Background(), app))

	app.Spec.Scaling = &paasv1beta1.ScalingPolicy{MinReplicas: 1, MaxReplicas: 4}
	err := c.Update(context.Background(), app)

	require.Error(t, err)
}

func TestVolumeCRD_accessModeDefaultsToReadWriteOnce(t *testing.T) {
	// Arrange: a client that never sends the field
	c := startCRDEnvtest(t)
	raw := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": paasv1beta1.GroupVersion.String(),
		"kind":       "Volume",
		"metadata":   map[string]any{"name": "vol-rawrawraw2", "namespace": "default"},
		"spec":       map[string]any{"name": "uploads", "displayName": "uploads", "sizeGB": int64(5)},
	}}

	// Act
	require.NoError(t, c.Create(context.Background(), raw))

	// Assert
	var got paasv1beta1.Volume
	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(raw), &got))
	require.Equal(t, paasv1beta1.VolumeAccessModeReadWriteOnce, got.Spec.AccessMode)
}

func TestVolumeCRD_acceptsReadWriteMany(t *testing.T) {
	c := startCRDEnvtest(t)
	v := newVolume(func(s *paasv1beta1.VolumeSpec) { s.AccessMode = paasv1beta1.VolumeAccessModeReadWriteMany })

	require.NoError(t, c.Create(context.Background(), v))
}

func TestVolumeCRD_rejectsAnUnknownAccessMode(t *testing.T) {
	c := startCRDEnvtest(t)
	v := newVolume(func(s *paasv1beta1.VolumeSpec) { s.AccessMode = "ReadOnlyMany" })

	require.Error(t, c.Create(context.Background(), v))
}

func TestVolumeCRD_accessModeIsImmutable(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	v := newVolume(nil)
	v.Name = "vol-accessmode1"
	require.NoError(t, c.Create(context.Background(), v))

	// Act
	v.Spec.AccessMode = paasv1beta1.VolumeAccessModeReadWriteMany
	err := c.Update(context.Background(), v)

	// Assert
	require.Error(t, err)
	require.Contains(t, err.Error(), "accessMode is immutable")
}

func TestApplicationCRD_onlyReadWriteManyVolumesLetAnApplicationScaleOut(t *testing.T) {
	many := func(ref, path string) paasv1beta1.VolumeMount {
		return paasv1beta1.VolumeMount{VolumeRef: ref, MountPath: path, AccessMode: paasv1beta1.VolumeAccessModeReadWriteMany}
	}
	once := paasv1beta1.VolumeMount{VolumeRef: "vol-bbbbbbbbbb", MountPath: "/once", AccessMode: paasv1beta1.VolumeAccessModeReadWriteOnce}
	unknown := paasv1beta1.VolumeMount{VolumeRef: "vol-bbbbbbbbbb", MountPath: "/unknown"}
	cases := map[string]struct {
		mounts  []paasv1beta1.VolumeMount
		wantErr bool
	}{
		"every one shared": {[]paasv1beta1.VolumeMount{many("vol-abcdefghij", "/a"), many("vol-cccccccccc", "/b")}, false},
		"one is not":       {[]paasv1beta1.VolumeMount{many("vol-abcdefghij", "/a"), once}, true},
		"one says no mode": {[]paasv1beta1.VolumeMount{many("vol-abcdefghij", "/a"), unknown}, true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := startCRDEnvtest(t)

			err := c.Create(context.Background(), appWithVolumes(&paasv1beta1.ScalingPolicy{MinReplicas: 2, MaxReplicas: 3}, tc.mounts...))

			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}
