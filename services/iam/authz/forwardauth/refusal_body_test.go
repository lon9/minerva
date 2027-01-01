package forwardauth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWriteMCPRefusal_SaysHowToProceed(t *testing.T) {
	rec := httptest.NewRecorder()

	writeMCPRefusal(rec, httptest.NewRequest(http.MethodGet, "/forwardauth", nil))

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
	var body struct{ Code, Message string }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if body.Code != "permission_denied" || body.Message != mcpRefusalMessage {
		t.Errorf("body = %+v", body)
	}
}
