package v1beta1_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func newJob(mutate func(*paasv1beta1.JobSpec)) *paasv1beta1.Job {
	j := &paasv1beta1.Job{
		Name: "job-abcdefghij", Namespace: "default",
		Spec: paasv1beta1.JobSpec{Name: "migrate", DisplayName: "migrate", BuildRef: "bld-aaaaaaaaaa"},
	}
	if mutate != nil {
		mutate(&j.Spec)
	}
	return j
}

func TestJobCRD_nameMustBeADNS1035LabelOfAtMost40Characters(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	cases := map[string]string{
		"empty":                  "",
		"upper case":             "Migrate",
		"starts with a digit":    "1migrate",
		"ends with a hyphen":     "migrate-",
		"longer than 40 letters": strings.Repeat("a", 41),
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			err := c.Create(context.Background(), newJob(func(s *paasv1beta1.JobSpec) { s.Name = value }))

			// Assert
			require.Error(t, err)
		})
	}
}

func TestJobCRD_nameIsImmutable(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	job := newJob(nil)
	job.Name = "job-name-immut1"
	require.NoError(t, c.Create(context.Background(), job))

	// Act
	job.Spec.Name = "renamed"
	err := c.Update(context.Background(), job)

	// Assert
	require.ErrorContains(t, err, "name is immutable")
}

func TestJobCRD_appliesTheDocumentedDefaults(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	job := newJob(nil)

	// Act
	require.NoError(t, c.Create(context.Background(), job))

	// Assert
	var got paasv1beta1.Job
	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(job), &got))
	require.Equal(t, paasv1beta1.JobConcurrencyForbid, got.Spec.ConcurrencyPolicy)
	require.Equal(t, int32(60), got.Spec.StartingDeadlineSeconds)
	require.Equal(t, int32(3600), got.Spec.ActiveDeadlineSeconds)
	require.Zero(t, got.Spec.BackoffLimit)
}

func TestJobCRD_acceptsAFiveFieldCronSchedule(t *testing.T) {
	c := startCRDEnvtest(t)
	job := newJob(func(s *paasv1beta1.JobSpec) { s.Schedule = "*/5 0-6 * * 1-5" })

	require.NoError(t, c.Create(context.Background(), job))
}

func TestJobCRD_rejectsSchedulesThatAreNotFiveFieldCron(t *testing.T) {
	cases := map[string]string{
		"descriptor":           "@hourly",
		"seconds field":        "0 */5 * * * *",
		"four fields":          "* * * *",
		"timezone prefix":      "TZ=Asia/Tokyo 0 * * * *",
		"cron timezone prefix": "CRON_TZ=Asia/Tokyo 0 * * * *",
		"double space":         "0  * * * *",
	}
	for name, schedule := range cases {
		t.Run(name, func(t *testing.T) {
			c := startCRDEnvtest(t)
			job := newJob(func(s *paasv1beta1.JobSpec) { s.Schedule = schedule })

			require.Error(t, c.Create(context.Background(), job))
		})
	}
}

func TestJobCRD_rejectsLimitsAboveTheCaps(t *testing.T) {
	cases := map[string]func(*paasv1beta1.JobSpec){
		"activeDeadlineSeconds above 6h": func(s *paasv1beta1.JobSpec) { s.ActiveDeadlineSeconds = 21601 },
		"backoffLimit above 6":           func(s *paasv1beta1.JobSpec) { s.BackoffLimit = 7 },
		"negative backoffLimit":          func(s *paasv1beta1.JobSpec) { s.BackoffLimit = -1 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := startCRDEnvtest(t)

			require.Error(t, c.Create(context.Background(), newJob(mutate)))
		})
	}
}

func TestJobCRD_rejectsUnknownConcurrencyPolicyAndReplace(t *testing.T) {
	c := startCRDEnvtest(t)
	job := newJob(func(s *paasv1beta1.JobSpec) { s.ConcurrencyPolicy = "Replace" })

	require.Error(t, c.Create(context.Background(), job))
}

func TestJobCRD_rejectsOversizedCommandAndArgs(t *testing.T) {
	cases := map[string]func(*paasv1beta1.JobSpec){
		"65 commands":   func(s *paasv1beta1.JobSpec) { s.Container.Command = make([]string, 65) },
		"65 args":       func(s *paasv1beta1.JobSpec) { s.Container.Args = make([]string, 65) },
		"long command":  func(s *paasv1beta1.JobSpec) { s.Container.Command = []string{string(make([]byte, 4097))} },
		"long argument": func(s *paasv1beta1.JobSpec) { s.Container.Args = []string{string(make([]byte, 4097))} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := startCRDEnvtest(t)

			require.Error(t, c.Create(context.Background(), newJob(mutate)))
		})
	}
}

func TestJobCRD_rejectsEmptyBuildRef(t *testing.T) {
	c := startCRDEnvtest(t)
	job := newJob(func(s *paasv1beta1.JobSpec) { s.BuildRef = "" })

	require.Error(t, c.Create(context.Background(), job))
}

func TestJobCRD_isMutable(t *testing.T) {
	// Arrange
	c := startCRDEnvtest(t)
	job := newJob(nil)
	require.NoError(t, c.Create(context.Background(), job))

	// Act
	job.Spec.Schedule = "0 3 * * *"
	job.Spec.BuildRef = "bld-bbbbbbbbbb"

	// Assert
	require.NoError(t, c.Update(context.Background(), job))
}

func TestJobCRD_acceptsAVolumeMount(t *testing.T) {
	c := startCRDEnvtest(t)
	j := newJob(func(s *paasv1beta1.JobSpec) {
		s.Volumes = []paasv1beta1.VolumeMount{{VolumeRef: "vol-abcdefghij", MountPath: "/data"}}
	})

	require.NoError(t, c.Create(context.Background(), j))
}

func TestJobCRD_rejectsAnUnsafeMountPathAndAConcurrentPolicyWithAVolume(t *testing.T) {
	cases := map[string]func(*paasv1beta1.JobSpec){
		"mount over etc": func(s *paasv1beta1.JobSpec) {
			s.Volumes = []paasv1beta1.VolumeMount{{VolumeRef: "vol-abcdefghij", MountPath: "/etc/ssl"}}
		},
		"same path twice": func(s *paasv1beta1.JobSpec) {
			s.Volumes = []paasv1beta1.VolumeMount{
				{VolumeRef: "vol-aaaaaaaaaa", MountPath: "/data"}, {VolumeRef: "vol-bbbbbbbbbb", MountPath: "/data"}}
		},
		"concurrent runs allowed": func(s *paasv1beta1.JobSpec) {
			s.ConcurrencyPolicy = paasv1beta1.JobConcurrencyAllow
			s.Volumes = []paasv1beta1.VolumeMount{{VolumeRef: "vol-abcdefghij", MountPath: "/data"}}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := startCRDEnvtest(t)

			err := c.Create(context.Background(), newJob(mutate))

			require.Error(t, err)
		})
	}
}
