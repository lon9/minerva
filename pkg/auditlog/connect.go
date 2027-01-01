package auditlog

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"

	"go.opentelemetry.io/otel"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/platformtls"
)

// sourceServicePattern is the shape audit-writer accepts for source_service
// (services/audit sourceNamePattern; services/audit/writer_compat_test pins the two together).
var sourceServicePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// ValidSourceService reports whether name is a source_service the writer
// accepts. Senders check it at startup: the writer refuses every event of any
// other name and the client resends refused batches, so a bad name would
// otherwise show only as a growing queue and then dropped events.
func ValidSourceService(name string) bool {
	return sourceServicePattern.MatchString(name)
}

// SenderConfig is what a sending service supplies to connect to audit-writer.
type SenderConfig struct {
	// WriterAddr is audit-writer's gRPC address. Empty turns recording off:
	// Connect returns Discard.
	WriterAddr string
	// SourceService must equal, exactly, the service_name the Operator
	// registered the sender's ServiceAccount under (not the OTel service name).
	SourceService string
	// TokenURL, ClientID and ClientSecret are the sender's own Hydra client,
	// used for a Client Credentials token for IngestAudience only.
	TokenURL     string
	ClientID     string
	ClientSecret string
	// CAFile is the private CA of the Platform's workload entryPoint, set by a
	// sender in a workload cluster: the connection and the token request then use
	// TLS and trust it (pkg/platformtls). Empty keeps the in-cluster plaintext.
	CAFile string
	// Logger receives the client's rejections, drops and send failures.
	Logger *slog.Logger
}

// Connect connects a sending service to audit-writer (audit-log-design.md 3.1節,
// ADR-0050). With no WriterAddr it returns Discard, so a deployment without the
// Audit Log Service runs unchanged. It must be called after the process's
// MeterProvider is set up: the client's metrics bind to it.
//
// The returned shutdown function flushes queued events and closes the
// connection; call it once, on the way out, with a context that bounds the wait.
// ctx is not what bounds the client's life: its values are kept but its
// cancellation is not, so the final flush can still fetch a token after the
// process has been told to stop.
func Connect(ctx context.Context, cfg SenderConfig) (Recorder, func(context.Context) error, error) {
	if cfg.WriterAddr == "" {
		return Discard, func(context.Context) error { return nil }, nil
	}
	if !ValidSourceService(cfg.SourceService) {
		return nil, nil, fmt.Errorf("auditlog: source_service %q must match %s (the writer refuses any other name)", cfg.SourceService, sourceServicePattern)
	}
	trust, err := platformtls.Load(cfg.CAFile)
	if err != nil {
		return nil, nil, fmt.Errorf("auditlog: %w", err)
	}
	client, err := Dial(cfg.WriterAddr,
		Config{
			SourceService: cfg.SourceService,
			Metrics:       NewOTelMetrics(otel.Meter(OTelMeterName)),
			Logger:        cfg.Logger,
		},
		// A second token source, for the ingest audience only: the gateway
		// token the sender's other outbound calls carry is useless here, and
		// this one is useless against IAM Admin (ADR-0050 Decision 5).
		append(trust.DialOptions(),
			grpc.WithPerRPCCredentials(NewIngestCredentials(tokenContext(ctx, trust), cfg.TokenURL, cfg.ClientID, cfg.ClientSecret)))...,
	)
	if err != nil {
		return nil, nil, fmt.Errorf("dial audit writer: %w", err)
	}
	return client, client.Shutdown, nil
}

// tokenContext is the context the ingest token source lives on. With a private CA it carries a
// client that trusts it; without one it is left bare, so NewIngestCredentials adds its own
// bounded client.
func tokenContext(ctx context.Context, trust *platformtls.Trust) context.Context {
	return trust.Context(context.WithoutCancel(ctx))
}
