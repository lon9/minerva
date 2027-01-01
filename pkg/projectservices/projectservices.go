// Package projectservices is the typed layer over pkg/eventbus for the
// Project enabled-services stream (ADR-0100): the subject scheme, the stream
// declaration, and the ProjectServicesChanged event. Project Service
// publishes; IAM Admin subscribes. The wire protobuf stays inside this
// package. It mirrors pkg/projectstate (ADR-0090).
package projectservices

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
	// StreamName is the JetStream stream holding the latest enabled-services
	// set per Project.
	StreamName = "PROJECT_SERVICES"

	subjectPrefix = "paas.project.services."
	filterSubject = subjectPrefix + ">"

	// maxStreamBytes bounds the stream (ADR-0045: every stream needs a
	// retention limit). One small message per Project makes this generous.
	maxStreamBytes = 256 << 20
)

// Event is the whole set of services enabled on a Project at one point.
// Version increases on every change; consumers ignore versions they already
// hold. An empty EnabledServices means every service is disabled.
type Event struct {
	ProjectID       string
	EnabledServices []string
	Version         int64
	OccurredAt      time.Time
}

// Subject returns the subject a Project's enabled services are published on.
func Subject(projectID string) string { return subjectPrefix + projectID }

// StreamSpec declares the PROJECT_SERVICES stream: last message per subject
// only, so replaying it is a snapshot of every Project's current enabled
// services (ADR-0100 Decision 2).
func StreamSpec() eventbus.StreamSpec {
	return eventbus.StreamSpec{
		Name:              StreamName,
		Subjects:          []string{filterSubject},
		MaxMsgsPerSubject: 1,
		MaxBytes:          maxStreamBytes,
	}
}

// Publish sends ev and waits for the broker's acknowledgement. The message ID
// is "<project>:<version>", so a retried publish of the same version is
// deduplicated by the broker.
func Publish(ctx context.Context, bus *eventbus.Bus, ev Event) error {
	if ev.ProjectID == "" {
		return fmt.Errorf("projectservices: publish: project id is required")
	}
	data, err := proto.Marshal(&eventsv1.ProjectServicesChanged{
		ProjectId:       ev.ProjectID,
		EnabledServices: ev.EnabledServices,
		ServicesVersion: ev.Version,
		OccurTime:       timestamppb.New(ev.OccurredAt),
	})
	if err != nil {
		return fmt.Errorf("projectservices: marshal event: %w", err)
	}
	msgID := fmt.Sprintf("%s:%d", ev.ProjectID, ev.Version)
	return bus.Publish(ctx, Subject(ev.ProjectID), msgID, data)
}

// Handler processes one enabled-services event. It must be idempotent and
// ignore events whose Version is not greater than the one it already holds.
type Handler func(ctx context.Context, ev Event) error

// Subscribe attaches handler to the durable consumer named durable on the
// PROJECT_SERVICES stream. The returned stop drains in-flight events.
func Subscribe(ctx context.Context, bus *eventbus.Bus, durable string, handler Handler) (stop func(), err error) {
	return bus.Subscribe(ctx, StreamName, durable, filterSubject, func(ctx context.Context, subject string, data []byte) error {
		ev, err := decode(data)
		if err != nil {
			return fmt.Errorf("projectservices: %s: %w", subject, err)
		}
		return handler(ctx, ev)
	})
}

func decode(data []byte) (Event, error) {
	var msg eventsv1.ProjectServicesChanged
	if err := proto.Unmarshal(data, &msg); err != nil {
		return Event{}, fmt.Errorf("unmarshal: %w", err)
	}
	if msg.GetProjectId() == "" {
		return Event{}, fmt.Errorf("invalid event: no project id")
	}
	return Event{
		ProjectID:       msg.GetProjectId(),
		EnabledServices: msg.GetEnabledServices(),
		Version:         msg.GetServicesVersion(),
		OccurredAt:      msg.GetOccurTime().AsTime(),
	}, nil
}
