package auditlogtest_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditlogtest"
)

func TestRecorder_collectsRecordedEventsInOrder(t *testing.T) {
	// Arrange
	rec := &auditlogtest.Recorder{}

	// Act
	rec.Record(context.Background(), auditlog.Event{Action: "a"})
	rec.Record(context.Background(), auditlog.Event{Action: "b"})

	// Assert
	if len(rec.Events) != 2 || rec.Events[0].Action != "a" || rec.Events[1].Action != "b" {
		t.Fatalf("Events = %+v, want a then b", rec.Events)
	}
}
