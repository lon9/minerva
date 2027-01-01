package auditlog_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/platformtls/platformtlstest"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

// A sender in a workload cluster reaches audit-writer through the Platform's workload entryPoint,
// whose certificate only the installation's private CA vouches for (ADR-0145).
func TestConnect_withAPrivateCADeliversOverTLS(t *testing.T) {
	// Arrange
	hydra, caFile := platformtlstest.Server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tls-token", "token_type": "Bearer", "expires_in": 3600})
	}))
	writer := &captureWriter{}
	addr := platformtlstest.GRPC(t, hydra, func(s *grpc.Server) { auditv1.RegisterAuditIngestServiceServer(s, writer) })

	// Act
	rec, shutdown, err := auditlog.Connect(context.Background(), auditlog.SenderConfig{
		WriterAddr: addr, SourceService: "orchestrator", TokenURL: hydra.URL, ClientID: "id", ClientSecret: "secret", CAFile: caFile,
	})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	rec.Record(context.Background(), auditlog.Event{
		ProjectID: "proj-1", ActorType: auditlog.ActorServiceAccount, ActorID: "sa-1",
		Action: "orchestrator.namespaces.create", Outcome: auditlog.OutcomeSuccess,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}

	// Assert
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if len(writer.sources) != 1 {
		t.Errorf("the writer received %d events, want 1", len(writer.sources))
	}
	if len(writer.auth) == 0 || writer.auth[0] != "Bearer tls-token" {
		t.Errorf("authorization = %v, want the token fetched over the private CA", writer.auth)
	}
}

func TestConnect_refusesAnUnreadableCAFile(t *testing.T) {
	_, _, err := auditlog.Connect(context.Background(), auditlog.SenderConfig{
		WriterAddr: "127.0.0.1:1", SourceService: "orchestrator", CAFile: "/nonexistent/ca.crt",
	})
	if err == nil {
		t.Fatal("Connect with a missing CA file: want an error")
	}
}
