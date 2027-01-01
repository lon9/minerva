package main

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type stubProjectStates struct {
	projectv1.ProjectPlatformAdminServiceClient
	state *projectv1.GetProjectStateResponse
}

func (s stubProjectStates) GetProjectState(context.Context, *projectv1.GetProjectStateRequest, ...grpc.CallOption) (*projectv1.GetProjectStateResponse, error) {
	return s.state, nil
}

func TestPlatformOrganizationsClosing(t *testing.T) {
	cases := []struct {
		name  string
		state *projectv1.GetProjectStateResponse
		want  bool
	}{
		{"active", &projectv1.GetProjectStateResponse{}, false},
		{"delete requested", &projectv1.GetProjectStateResponse{DeleteRequested: true}, true},
		{"deleting", &projectv1.GetProjectStateResponse{Deleting: true}, true},
		{"deleted", &projectv1.GetProjectStateResponse{Deleted: true}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			orgs := platformOrganizations{projects: stubProjectStates{state: c.state}}

			got, err := orgs.Closing(context.Background(), "p-1")

			assert.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
}
