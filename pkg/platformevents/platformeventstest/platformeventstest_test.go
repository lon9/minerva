package platformeventstest_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/platformevents/platformeventstest"
)

func TestRecorder_collectsRecordedEventsInOrder(t *testing.T) {
	// Arrange
	rec := &platformeventstest.Recorder{}

	// Act
	rec.Record(context.Background(), platformevents.Event{EventType: "a"})
	rec.Record(context.Background(), platformevents.Event{EventType: "b"})

	// Assert
	if len(rec.Events) != 2 || rec.Events[0].EventType != "a" || rec.Events[1].EventType != "b" {
		t.Fatalf("Events = %+v, want a then b", rec.Events)
	}
}
