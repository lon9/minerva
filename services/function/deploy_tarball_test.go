package function_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	"github.com/lon9/minerva/services/function"
)

func TestService_DeployFunction_BuildsAnUploadedSourceWithBuildpacks(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), functionWithUID())
	trigger := &fakeBuildTrigger{}
	in := deployInput()
	ref := "0b0f8a3e-6c7d-4a52-9d57-3f1c2f6a9b11." + strings.Repeat("a1", 32)
	in.Source = &buildv1.BuildSource{Source: &buildv1.BuildSource_TarballObjectRef{TarballObjectRef: ref}}

	_, err := newService(c, function.WithBuildTrigger(trigger)).DeployFunction(context.Background(), in)

	require.NoError(t, err)
	require.Equal(t, paasv1beta1.BuildSource{Type: paasv1beta1.BuildSourceTarball, TarballObjectRef: ref}, trigger.got.Source)
	require.Equal(t, paasv1beta1.BuilderBuildpacks, trigger.got.Builder)
}
