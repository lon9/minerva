package workloadspec_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/workloadspec"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

func TestResourcesFromProto_NilIsNil(t *testing.T) {
	// Act
	got, err := workloadspec.ResourcesFromProto(nil)

	// Assert
	require.NoError(t, err)
	require.Nil(t, got)
}

func TestResourcesFromProto_ParsesRequestsAndLimits(t *testing.T) {
	// Arrange
	in := &applicationv1.ResourceRequirements{
		Requests: &applicationv1.ResourceQuantities{Cpu: "250m", Memory: "128Mi"},
		Limits:   &applicationv1.ResourceQuantities{Memory: "512Mi"},
	}

	// Act
	got, err := workloadspec.ResourcesFromProto(in)

	// Assert
	require.NoError(t, err)
	cpu, mem := got.Requests[corev1.ResourceCPU], got.Requests[corev1.ResourceMemory]
	limitMem := got.Limits[corev1.ResourceMemory]
	require.True(t, resource.MustParse("250m").Equal(cpu))
	require.True(t, resource.MustParse("128Mi").Equal(mem))
	require.True(t, resource.MustParse("512Mi").Equal(limitMem))
	require.NotContains(t, got.Limits, corev1.ResourceCPU)
}

func TestResourcesFromProto_RejectsMalformedQuantity(t *testing.T) {
	tests := map[string]*applicationv1.ResourceRequirements{
		"request cpu":  {Requests: &applicationv1.ResourceQuantities{Cpu: "lots"}},
		"limit memory": {Limits: &applicationv1.ResourceQuantities{Memory: "12 gigs"}},
	}
	for name, in := range tests {
		t.Run(name, func(t *testing.T) {
			// Act
			_, err := workloadspec.ResourcesFromProto(in)

			// Assert
			require.ErrorIs(t, err, workloadspec.ErrInvalidQuantity)
		})
	}
}

func TestResourcesFromProto_EmptyQuantitiesBecomeNil(t *testing.T) {
	// Act
	got, err := workloadspec.ResourcesFromProto(&applicationv1.ResourceRequirements{Requests: &applicationv1.ResourceQuantities{}})

	// Assert
	require.NoError(t, err)
	require.Empty(t, got.Requests)
}

func TestResourcesToProto_RendersQuantities(t *testing.T) {
	// Arrange
	spec := &paasv1beta1.ResourceSpec{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("250m")},
		Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("512Mi")},
	}

	// Act
	got := workloadspec.ResourcesToProto(spec)

	// Assert
	require.Equal(t, "250m", got.GetRequests().GetCpu())
	require.Equal(t, "512Mi", got.GetLimits().GetMemory())
	require.Nil(t, workloadspec.ResourcesToProto(nil))
}
