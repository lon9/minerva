package v1beta1_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func newWorkspaceObject(mutate func(*paasv1beta1.WorkspaceSpec)) *paasv1beta1.Workspace {
	ws := &paasv1beta1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: "ws-abcdefghij", Namespace: "default"},
		Spec: paasv1beta1.WorkspaceSpec{
			Name: "scratch", Image: "registry.example.com/base:1", Plan: paasv1beta1.WorkspacePlanSmall,
			ExpireTime: metav1.NewTime(time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)),
		},
	}
	if mutate != nil {
		mutate(&ws.Spec)
	}
	return ws
}

func TestWorkspaceCRD_hasNoNetworkByDefault(t *testing.T) {
	c := startCRDEnvtest(t)
	ws := newWorkspaceObject(nil)

	require.NoError(t, c.Create(context.Background(), ws))

	var got paasv1beta1.Workspace
	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(ws), &got))
	require.Equal(t, paasv1beta1.WorkspaceNetworkNone, got.Spec.Network)
}

func TestWorkspaceCRD_rejectsValuesOutsideTheAllowedSets(t *testing.T) {
	cases := map[string]func(*paasv1beta1.WorkspaceSpec){
		"unknown plan":    func(s *paasv1beta1.WorkspaceSpec) { s.Plan = "ws.huge" },
		"unknown network": func(s *paasv1beta1.WorkspaceSpec) { s.Network = "VPN" },
		"no image":        func(s *paasv1beta1.WorkspaceSpec) { s.Image = "" },
		"upper case name": func(s *paasv1beta1.WorkspaceSpec) { s.Name = "Scratch" },
		"name over 40":    func(s *paasv1beta1.WorkspaceSpec) { s.Name = strings.Repeat("a", 41) },
	}
	c := startCRDEnvtest(t)
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			require.Error(t, c.Create(context.Background(), newWorkspaceObject(mutate)))
		})
	}
}

// The Pod is made once, so nothing that shapes it may change afterwards, the network least of all.
func TestWorkspaceCRD_specIsImmutable(t *testing.T) {
	c := startCRDEnvtest(t)
	require.NoError(t, c.Create(context.Background(), newWorkspaceObject(nil)))
	cases := map[string]func(*paasv1beta1.WorkspaceSpec){
		"name":       func(s *paasv1beta1.WorkspaceSpec) { s.Name = "other" },
		"image":      func(s *paasv1beta1.WorkspaceSpec) { s.Image = "registry.example.com/other:1" },
		"plan":       func(s *paasv1beta1.WorkspaceSpec) { s.Plan = paasv1beta1.WorkspacePlanMedium },
		"network":    func(s *paasv1beta1.WorkspaceSpec) { s.Network = paasv1beta1.WorkspaceNetworkInternet },
		"expireTime": func(s *paasv1beta1.WorkspaceSpec) { s.ExpireTime = metav1.NewTime(s.ExpireTime.Add(time.Hour)) },
	}
	for field, mutate := range cases {
		t.Run(field, func(t *testing.T) {
			var got paasv1beta1.Workspace
			require.NoError(t, c.Get(context.Background(), client.ObjectKey{Namespace: "default", Name: "ws-abcdefghij"}, &got))
			mutate(&got.Spec)

			err := c.Update(context.Background(), &got)

			require.ErrorContains(t, err, field+" is immutable")
		})
	}
}

func workspaceVolume(mutate func(*paasv1beta1.WorkspaceVolumeMount)) paasv1beta1.WorkspaceVolumeMount {
	m := paasv1beta1.WorkspaceVolumeMount{VolumeRef: "vol-aaaaaaaaaa", MountPath: "/work", SubPath: "tasks/t1"}
	if mutate != nil {
		mutate(&m)
	}
	return m
}

func TestWorkspaceCRD_acceptsVolumeMounts(t *testing.T) {
	c := startCRDEnvtest(t)
	ws := newWorkspaceObject(func(s *paasv1beta1.WorkspaceSpec) {
		s.Volumes = []paasv1beta1.WorkspaceVolumeMount{
			workspaceVolume(nil),
			workspaceVolume(func(m *paasv1beta1.WorkspaceVolumeMount) {
				m.MountPath, m.SubPath, m.ReadOnly = "/shared", "shared", true
			}),
		}
	})
	ws.Name = "ws-vols-accepted"

	require.NoError(t, c.Create(context.Background(), ws))
}

func TestWorkspaceCRD_rejectsUnsafeVolumeMounts(t *testing.T) {
	cases := map[string]func(*paasv1beta1.WorkspaceVolumeMount){
		"sub path climbs out":    func(m *paasv1beta1.WorkspaceVolumeMount) { m.SubPath = "tasks/../other" },
		"absolute sub path":      func(m *paasv1beta1.WorkspaceVolumeMount) { m.SubPath = "/tasks/t1" },
		"empty sub path":         func(m *paasv1beta1.WorkspaceVolumeMount) { m.SubPath = "" },
		"relative mount path":    func(m *paasv1beta1.WorkspaceVolumeMount) { m.MountPath = "work" },
		"mount path with ..":     func(m *paasv1beta1.WorkspaceVolumeMount) { m.MountPath = "/work/../etc" },
		"mount path under /proc": func(m *paasv1beta1.WorkspaceVolumeMount) { m.MountPath = "/proc/x" },
		"mount path is the root": func(m *paasv1beta1.WorkspaceVolumeMount) { m.MountPath = "/" },
		"no volume":              func(m *paasv1beta1.WorkspaceVolumeMount) { m.VolumeRef = "" },
	}
	c := startCRDEnvtest(t)
	i := 0
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			ws := newWorkspaceObject(func(s *paasv1beta1.WorkspaceSpec) {
				s.Volumes = []paasv1beta1.WorkspaceVolumeMount{workspaceVolume(mutate)}
			})
			i++
			ws.Name = "ws-vols-bad-" + string(rune('a'+i))
			require.Error(t, c.Create(context.Background(), ws))
		})
	}
}

func TestWorkspaceCRD_volumesAreImmutable(t *testing.T) {
	c := startCRDEnvtest(t)
	ws := newWorkspaceObject(func(s *paasv1beta1.WorkspaceSpec) {
		s.Volumes = []paasv1beta1.WorkspaceVolumeMount{workspaceVolume(nil)}
	})
	ws.Name = "ws-vols-immutable"
	require.NoError(t, c.Create(context.Background(), ws))
	plain := newWorkspaceObject(nil)
	plain.Name = "ws-vols-none"
	require.NoError(t, c.Create(context.Background(), plain))

	var got paasv1beta1.Workspace
	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(ws), &got))
	got.Spec.Volumes = nil
	require.ErrorContains(t, c.Update(context.Background(), &got), "volumes is immutable")

	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(plain), &got))
	got.Spec.Volumes = []paasv1beta1.WorkspaceVolumeMount{workspaceVolume(nil)}
	require.ErrorContains(t, c.Update(context.Background(), &got), "volumes is immutable")
}

func accessEntry(mutate func(*paasv1beta1.WorkspaceApplicationAccess)) paasv1beta1.WorkspaceApplicationAccess {
	a := paasv1beta1.WorkspaceApplicationAccess{ApplicationRef: "app-aaaaaaaaaa", Name: "postgres", Ports: []int32{5432}}
	if mutate != nil {
		mutate(&a)
	}
	return a
}

func TestWorkspaceCRD_acceptsApplicationAccess(t *testing.T) {
	c := startCRDEnvtest(t)
	ws := newWorkspaceObject(func(s *paasv1beta1.WorkspaceSpec) {
		s.ApplicationAccess = []paasv1beta1.WorkspaceApplicationAccess{accessEntry(nil)}
	})
	ws.Name = "ws-access-accepted"

	require.NoError(t, c.Create(context.Background(), ws))
}

func TestWorkspaceCRD_rejectsMalformedApplicationAccess(t *testing.T) {
	c := startCRDEnvtest(t)
	cases := map[string]paasv1beta1.WorkspaceApplicationAccess{
		"no ports":       accessEntry(func(a *paasv1beta1.WorkspaceApplicationAccess) { a.Ports = nil }),
		"too many ports": accessEntry(func(a *paasv1beta1.WorkspaceApplicationAccess) { a.Ports = []int32{1, 2, 3, 4, 5} }),
		"port zero":      accessEntry(func(a *paasv1beta1.WorkspaceApplicationAccess) { a.Ports = []int32{0} }),
		"port too large": accessEntry(func(a *paasv1beta1.WorkspaceApplicationAccess) { a.Ports = []int32{65536} }),
		"no name":        accessEntry(func(a *paasv1beta1.WorkspaceApplicationAccess) { a.Name = "" }),
	}
	for name, entry := range cases {
		t.Run(name, func(t *testing.T) {
			ws := newWorkspaceObject(func(s *paasv1beta1.WorkspaceSpec) {
				s.ApplicationAccess = []paasv1beta1.WorkspaceApplicationAccess{entry}
			})
			ws.Name = "ws-access-" + strings.ReplaceAll(name, " ", "-")

			require.Error(t, c.Create(context.Background(), ws))
		})
	}
}

func TestWorkspaceCRD_applicationAccessIsImmutable(t *testing.T) {
	c := startCRDEnvtest(t)
	ws := newWorkspaceObject(func(s *paasv1beta1.WorkspaceSpec) {
		s.ApplicationAccess = []paasv1beta1.WorkspaceApplicationAccess{accessEntry(nil)}
	})
	ws.Name = "ws-access-immutable"
	require.NoError(t, c.Create(context.Background(), ws))
	var got paasv1beta1.Workspace
	require.NoError(t, c.Get(context.Background(), client.ObjectKey{Namespace: "default", Name: ws.Name}, &got))

	got.Spec.ApplicationAccess[0].Ports = []int32{6379}
	err := c.Update(context.Background(), &got)

	require.ErrorContains(t, err, "applicationAccess is immutable")
}
