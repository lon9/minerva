package hydralogin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/otel/trace"

	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

// TestCallbackHandler_ServeHTTP_logsOperatorRegistrationFailureWithTraceCorrelation
// proves the bootstrap-operator-registration failure log (design doc 10.4:
// "logged rather than surfaced as a request error") goes through
// CallbackHandler.Logger via r.Context() rather than the bare log package,
// so a record logged during a traced request picks up trace_id/span_id
// (design doc 11章, pkg/observability.WrapSlogHandler).
func TestCallbackHandler_ServeHTTP_logsOperatorRegistrationFailureWithTraceCorrelation(t *testing.T) {
	// Arrange
	var buf bytes.Buffer
	logger := slog.New(observability.WrapSlogHandler(slog.NewJSONHandler(&buf, nil)))

	hydra := &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "operator@example.com"}}
	users := &fakeUserResolver{userID: "user-1"}
	operators := &fakeOperatorRegistrar{err: errors.New("db unavailable")}
	h := &hydralogin.CallbackHandler{
		Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users,
		Operators:              operators,
		BootstrapOperatorEmail: "operator@example.com",
		Logger:                 logger,
	}

	traceID, err := trace.TraceIDFromHex("0102030405060708090a0b0c0d0e0f10")
	if err != nil {
		t.Fatalf("TraceIDFromHex: %v", err)
	}
	spanID, err := trace.SpanIDFromHex("0102030405060708")
	if err != nil {
		t.Fatalf("SpanIDFromHex: %v", err)
	}
	sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled})
	ctx := trace.ContextWithSpanContext(context.Background(), sc)

	req := callbackRequest("auth-code-abc").WithContext(ctx)
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d (operator registration failure must not block login)", rec.Code, http.StatusFound)
	}
	var logLine map[string]any
	if err := json.Unmarshal(buf.Bytes(), &logLine); err != nil {
		t.Fatalf("log output is not valid JSON: %v (output: %s)", err, buf.String())
	}
	if got := logLine["trace_id"]; got != traceID.String() {
		t.Fatalf("log trace_id = %v, want %q", got, traceID.String())
	}
	if got := logLine["span_id"]; got != spanID.String() {
		t.Fatalf("log span_id = %v, want %q", got, spanID.String())
	}
	if got := logLine["user_id"]; got != "user-1" {
		t.Fatalf("log user_id = %v, want %q", got, "user-1")
	}
}

// TestCallbackHandler_ServeHTTP_defaultsToSlogDefaultWhenLoggerUnset proves a
// nil Logger doesn't panic - CallbackHandler must stay usable without every
// caller wiring one up explicitly (e.g. tests elsewhere in this package that
// construct CallbackHandler without a Logger field).
func TestCallbackHandler_ServeHTTP_defaultsToSlogDefaultWhenLoggerUnset(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/dashboard"}
	google := &fakeProvider{identity: hydralogin.Identity{EmailVerified: true, Subject: "google-sub-1", Email: "operator@example.com"}}
	users := &fakeUserResolver{userID: "user-1"}
	operators := &fakeOperatorRegistrar{err: errors.New("db unavailable")}
	h := &hydralogin.CallbackHandler{
		Hydra: hydra, Providers: oneProvider(google), State: testStateCodec, Users: users,
		Operators:              operators,
		BootstrapOperatorEmail: "operator@example.com",
	}
	req := callbackRequest("auth-code-abc")
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
	}
}
