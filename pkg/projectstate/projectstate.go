// Package projectstate is the typed layer over pkg/eventbus for the Project
// lifecycle state stream (ADR-0090): the subject scheme, the stream
// declaration, and the ProjectStateChanged event. Project Service publishes;
// IAM (and any later consumer) subscribes. The wire protobuf stays inside this
// package.
package projectstate

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/pkg/eventbus"
	eventsv1 "github.com/lon9/minerva/proto/paas/events/v1"
)

const (
	// StreamName is the JetStream stream holding the latest state per Project.
	StreamName = "PROJECT_STATE"

	subjectPrefix = "paas.project.state."
	filterSubject = subjectPrefix + ">"

	// maxStreamBytes bounds the stream (ADR-0045: every stream needs a
	// retention limit). One small message per Project makes this generous.
	maxStreamBytes = 256 << 20
)

// State is a Project lifecycle state (ADR-0074), with the same string values
// Project Service stores.
type State string

const (
	Active          State = "ACTIVE"
	DeleteRequested State = "DELETE_REQUESTED"
	Deleting        State = "DELETING"
	Deleted         State = "DELETED"
)

// ParseState validates s as one of the four lifecycle states.
func ParseState(s string) (State, error) {
	switch st := State(s); st {
	case Active, DeleteRequested, Deleting, Deleted:
		return st, nil
	default:
		return "", fmt.Errorf("projectstate: unknown state %q", s)
	}
}

// Event is one Project state change. Version increases by one on each
// transition; consumers ignore versions they already have.
type Event struct {
	ProjectID  string
	State      State
	Version    int64
	OccurredAt time.Time
}

// Subject returns the subject a Project's state is published on.
func Subject(projectID string) string { return subjectPrefix + projectID }

// StreamSpec declares the PROJECT_STATE stream: last message per subject only,
// so replaying it is a snapshot of every Project's current state (ADR-0090
// Decision 2).
func StreamSpec() eventbus.StreamSpec {
	return eventbus.StreamSpec{
		Name:              StreamName,
		Subjects:          []string{filterSubject},
		MaxMsgsPerSubject: 1,
		MaxBytes:          maxStreamBytes,
	}
}

var (
	stateToProto = map[State]eventsv1.ProjectLifecycleState{
		Active:          eventsv1.ProjectLifecycleState_PROJECT_LIFECYCLE_STATE_ACTIVE,
		DeleteRequested: eventsv1.ProjectLifecycleState_PROJECT_LIFECYCLE_STATE_DELETE_REQUESTED,
		Deleting:        eventsv1.ProjectLifecycleState_PROJECT_LIFECYCLE_STATE_DELETING,
		Deleted:         eventsv1.ProjectLifecycleState_PROJECT_LIFECYCLE_STATE_DELETED,
	}
	stateFromProto = func() map[eventsv1.ProjectLifecycleState]State {
		m := make(map[eventsv1.ProjectLifecycleState]State, len(stateToProto))
		for s, p := range stateToProto {
			m[p] = s
		}
		return m
	}()
)

// Publish sends ev and waits for the broker's acknowledgement. The message ID
// is "<project>:<version>", so a retried publish of the same version is
// deduplicated by the broker.
func Publish(ctx context.Context, bus *eventbus.Bus, ev Event) error {
	if ev.ProjectID == "" {
		return fmt.Errorf("projectstate: publish: project id is required")
	}
	wireState, ok := stateToProto[ev.State]
	if !ok {
		return fmt.Errorf("projectstate: publish %s: unknown state %q", ev.ProjectID, ev.State)
	}
	data, err := proto.Marshal(&eventsv1.ProjectStateChanged{
		ProjectId:    ev.ProjectID,
		State:        wireState,
		StateVersion: ev.Version,
		OccurTime:    timestamppb.New(ev.OccurredAt),
	})
	if err != nil {
		return fmt.Errorf("projectstate: marshal event: %w", err)
	}
	msgID := fmt.Sprintf("%s:%d", ev.ProjectID, ev.Version)
	return bus.Publish(ctx, Subject(ev.ProjectID), msgID, data)
}

// Handler processes one Project state event. It must be idempotent and ignore
// events whose Version is not greater than the state it already holds.
type Handler func(ctx context.Context, ev Event) error

// Subscribe attaches handler to the durable consumer named durable on the
// PROJECT_STATE stream. The returned stop drains in-flight events.
func Subscribe(ctx context.Context, bus *eventbus.Bus, durable string, handler Handler) (stop func(), err error) {
	return bus.Subscribe(ctx, StreamName, durable, filterSubject, func(ctx context.Context, subject string, data []byte) error {
		ev, err := decode(data)
		if err != nil {
			return fmt.Errorf("projectstate: %s: %w", subject, err)
		}
		return handler(ctx, ev)
	})
}

func decode(data []byte) (Event, error) {
	var msg eventsv1.ProjectStateChanged
	if err := proto.Unmarshal(data, &msg); err != nil {
		return Event{}, fmt.Errorf("unmarshal: %w", err)
	}
	state, ok := stateFromProto[msg.GetState()]
	if !ok || msg.GetProjectId() == "" {
		return Event{}, fmt.Errorf("invalid event (project %q, state %v)", msg.GetProjectId(), msg.GetState())
	}
	return Event{
		ProjectID:  msg.GetProjectId(),
		State:      state,
		Version:    msg.GetStateVersion(),
		OccurredAt: msg.GetOccurTime().AsTime(),
	}, nil
}
