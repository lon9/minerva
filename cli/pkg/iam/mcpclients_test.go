package iam_test

import (
	"context"
	"strings"
	"testing"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeMcpClientAdmin struct {
	iamv1.UnimplementedIamAdminServiceServer
	deleted []string
}

func (f *fakeMcpClientAdmin) ListMcpClients(context.Context, *iamv1.ListMcpClientsRequest) (*iamv1.ListMcpClientsResponse, error) {
	return &iamv1.ListMcpClientsResponse{McpClients: []*iamv1.McpClient{{ClientId: "c-1", Name: "Agent A"}}}, nil
}

func (f *fakeMcpClientAdmin) DeleteMcpClient(_ context.Context, req *iamv1.DeleteMcpClientRequest) (*iamv1.DeleteMcpClientResponse, error) {
	f.deleted = append(f.deleted, req.GetClientId())
	return &iamv1.DeleteMcpClientResponse{}, nil
}

func TestMcpClientsList_RendersTheCallersClients(t *testing.T) {
	f, stdout := newTestFactory(t, &fakeMcpClientAdmin{}, nil)

	if err := execIAMCommand(t, f, stdout, "iam", "mcp-clients", "list"); err != nil {
		t.Fatalf("execIAMCommand: %v", err)
	}

	if out := stdout.String(); !strings.Contains(out, "c-1") || !strings.Contains(out, "Agent A") {
		t.Errorf("output = %q", out)
	}
}

func TestMcpClientsDelete_DeletesWithYes(t *testing.T) {
	fake := &fakeMcpClientAdmin{}
	f, stdout := newTestFactory(t, fake, nil)

	if err := execIAMCommand(t, f, stdout, "iam", "mcp-clients", "delete", "c-1", "--yes"); err != nil {
		t.Fatalf("execIAMCommand: %v", err)
	}

	if len(fake.deleted) != 1 || fake.deleted[0] != "c-1" {
		t.Errorf("deleted = %v", fake.deleted)
	}
}
