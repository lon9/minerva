package recorderlife_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/recorderlife"
)

var spec = recorderlife.Spec{Service: "svc-admin", Noun: "audit recording", Client: "audit client", AddrKey: "writer"}

func newLogger() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, nil)), &buf
}

func TestAnnounce_off(t *testing.T) {
	logger, buf := newLogger()
	recorderlife.Announce(context.Background(), logger, spec, "", "svc", "SVC_ADMIN_AUDIT_WRITER_ADDR", "no Svc events are recorded")
	want := `msg="svc-admin: audit recording is off (SVC_ADMIN_AUDIT_WRITER_ADDR is unset); no Svc events are recorded"`
	if !strings.Contains(buf.String(), want) {
		t.Fatalf("log = %q, want it to contain %q", buf.String(), want)
	}
}

func TestAnnounce_on(t *testing.T) {
	logger, buf := newLogger()
	recorderlife.Announce(context.Background(), logger, spec, "writer:443", "svc", "ENV", "unused")
	for _, want := range []string{`msg="svc-admin: audit recording is on"`, "writer=writer:443", "source_service=svc"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("log = %q, want it to contain %q", buf.String(), want)
		}
	}
}

func TestShutdownOnExit_boundsTheFlushAndSurvivesACancelledContext(t *testing.T) {
	logger, buf := newLogger()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var gotErr error
	var deadline time.Time
	recorderlife.ShutdownOnExit(ctx, logger, spec, func(c context.Context) error {
		gotErr = c.Err()
		deadline, _ = c.Deadline()
		return nil
	})
	if gotErr != nil {
		t.Errorf("shutdown ctx err = %v, want nil (a cancelled parent must not abort the final flush)", gotErr)
	}
	if d := time.Until(deadline); d <= 0 || d > recorderlife.ShutdownTimeout {
		t.Errorf("shutdown deadline in %v, want within (0, %v]", d, recorderlife.ShutdownTimeout)
	}
	if buf.Len() != 0 {
		t.Errorf("unexpected log on success: %q", buf.String())
	}
}

func TestShutdownOnExit_logsAFailure(t *testing.T) {
	logger, buf := newLogger()
	recorderlife.ShutdownOnExit(context.Background(), logger, spec, func(context.Context) error { return errors.New("boom") })
	for _, want := range []string{`msg="svc-admin: audit client shutdown; queued events may be lost"`, "error=boom"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("log = %q, want it to contain %q", buf.String(), want)
		}
	}
}
