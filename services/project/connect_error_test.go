package project

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/projectrepo"
)

func TestConnectError_UnrecognizedErrorDoesNotLeakDetail(t *testing.T) {
	s := &Server{}
	secret := errors.New("pq: password authentication failed for user \"minerva\"")

	err := s.connectError(context.Background(), secret)

	if code := connect.CodeOf(err); code != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal", code)
	}
	if strings.Contains(err.Error(), "password") {
		t.Fatalf("client-facing error leaks the underlying detail: %v", err)
	}
}

func TestConnectError_NilIsNil(t *testing.T) {
	if err := (&Server{}).connectError(context.Background(), nil); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
}

func TestConnectError_NoClusterCapacityIsResourceExhausted(t *testing.T) {
	s := &Server{}

	err := s.connectError(context.Background(), fmt.Errorf("create: %w", projectrepo.ErrNoClusterCapacity))

	if code := connect.CodeOf(err); code != connect.CodeResourceExhausted {
		t.Fatalf("code = %v, want ResourceExhausted", code)
	}
}

func TestProjectToProto_CarriesClusterID(t *testing.T) {
	got := projectToProto(projectrepo.Project{ID: "p1", ClusterID: "cluster-b"})

	if got.GetClusterId() != "cluster-b" {
		t.Fatalf("ClusterId = %q, want cluster-b", got.GetClusterId())
	}
}
