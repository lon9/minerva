package secret

import (
	"testing"

	"github.com/lon9/minerva/db/secretrepo"
)

func TestSecretToProtoReportsTheOwningTask(t *testing.T) {
	got := (&Service{}).secretToProto(secretrepo.Secret{TaskID: "t1"})

	if got.GetTaskId() != "t1" {
		t.Fatalf("task_id = %q, want t1", got.GetTaskId())
	}
}
