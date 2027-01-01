package platformevents

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"

	"go.opentelemetry.io/otel"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/platformtls"
)

// sourceServicePattern is the shape notification-worker accepts for a
// trusted system service name (services/audit sourceNamePattern reused for
// the same shape, ADR-0050).
var sourceServicePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// ValidSourceService reports whether name is a source_service
// notification-worker's authenticated peer can be. Senders check it at
// startup, matching pkg/auditlog.ValidSourceService.
func ValidSourceService(name string) bool {
	return sourceServicePattern.MatchString(name)
}

// SenderConfig is what a sending service supplies to connect to
// notification-worker.
type SenderConfig struct {
	// WorkerAddr is notification-worker's gRPC address. Empty turns
	// publishing off: Connect returns Discard.
	WorkerAddr string
	// SourceService must equal, exactly, the service_name the Operator
	// registered the sender's ServiceAccount under (not the OTel service
	// name).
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

// Connect connects a sending service to notification-worker
// (notification-service-design.md 3章, ADR-0053). With no WorkerAddr it
// returns Discard, so a deployment without the Notification Service runs
// unchanged. It must be called after the process's MeterProvider is set up:
// the client's metrics bind to it.
//
// The returned shutdown function flushes queued events and closes the
// connection; call it once, on the way out, with a context that bounds the
// wait. ctx is not what bounds the client's life: its values are kept but
// its cancellation is not, so the final flush can still fetch a token after
// the process has been told to stop.
func Connect(ctx context.Context, cfg SenderConfig) (Recorder, func(context.Context) error, error) {
	if cfg.WorkerAddr == "" {
		return Discard, func(context.Context) error { return nil }, nil
	}
	if !ValidSourceService(cfg.SourceService) {
		return nil, nil, fmt.Errorf("platformevents: source_service %q must match %s (notification-worker refuses any other name)", cfg.SourceService, sourceServicePattern)
	}
	trust, err := platformtls.Load(cfg.CAFile)
	if err != nil {
		return nil, nil, fmt.Errorf("platformevents: %w", err)
	}
	client, err := Dial(cfg.WorkerAddr,
		Config{
			SourceService: cfg.SourceService,
			Metrics:       NewOTelMetrics(otel.Meter(OTelMeterName)),
			Logger:        cfg.Logger,
		},
		append(trust.DialOptions(),
			grpc.WithPerRPCCredentials(NewIngestCredentials(trust.Context(context.WithoutCancel(ctx)), cfg.TokenURL, cfg.ClientID, cfg.ClientSecret)))...,
	)
	if err != nil {
		return nil, nil, fmt.Errorf("dial notification worker: %w", err)
	}
	return client, client.Shutdown, nil
}
