package main

import (
	"context"
	"testing"

	"google.golang.org/grpc"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type environmentLister struct {
	projectv1.ProjectServiceClient
	envs []*projectv1.Environment
}

func (l environmentLister) ListEnvironments(context.Context, *projectv1.ListEnvironmentsRequest, ...grpc.CallOption) (*projectv1.ListEnvironmentsResponse, error) {
	return &projectv1.ListEnvironmentsResponse{Environments: l.envs}, nil
}

func TestProjectCluster(t *testing.T) {
	tests := []struct {
		name    string
		envs    []*projectv1.Environment
		want    string
		wantErr bool
	}{
		{name: "no environment runs nowhere"},
		{name: "reads the cluster of an environment", envs: []*projectv1.Environment{{ClusterId: "c1"}}, want: "c1"},
		{name: "an environment without a cluster is not zero usage", envs: []*projectv1.Environment{{EnvironmentId: "e1"}}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := projectCluster(environmentLister{envs: tt.envs})(context.Background(), "p1")
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Fatalf("projectCluster() = %q, %v; want %q, error %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}
