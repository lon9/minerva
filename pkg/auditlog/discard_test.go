package auditlog

import (
	"context"
	"testing"
)

func TestDiscard_AcceptsEventsWithoutDoingAnything(t *testing.T) {
	// Arrange: the recorder a service uses when audit is not configured.
	var r = Discard

	// Act + Assert: it must be usable as-is and never panic or block.
	r.Record(context.Background(), Event{})
	r.Record(context.Background(), validEvent())
}

func validEvent() Event {
	return Event{
		ProjectID:    "proj-1",
		ActorType:    ActorUser,
		ActorID:      "user-1",
		Action:       "iam.rolebindings.create",
		ResourceType: "role_binding",
		ResourceID:   "rb-1",
		Outcome:      OutcomeSuccess,
		Metadata:     `{"role":"viewer"}`,
	}
}
