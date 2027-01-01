package svcoperator

import (
	"errors"
	"testing"

	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
)

func TestProjectDeletedResponse(t *testing.T) {
	tests := []struct {
		name       string
		remaining  int
		err        error
		wantStatus serviceoperatorv1.OnProjectDeletedResponse_Status
		wantReason string
	}{
		{"error is failed even with remaining", 3, errors.New("boom"), serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED, "boom"},
		{"remaining is in progress", 2, nil, serviceoperatorv1.OnProjectDeletedResponse_STATUS_IN_PROGRESS, ""},
		{"nothing left is done", 0, nil, serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ProjectDeletedResponse(tt.remaining, tt.err)
			if got.GetStatus() != tt.wantStatus || got.GetReason() != tt.wantReason {
				t.Fatalf("got status=%v reason=%q, want %v %q", got.GetStatus(), got.GetReason(), tt.wantStatus, tt.wantReason)
			}
		})
	}
}
