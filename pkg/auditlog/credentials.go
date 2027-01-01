package auditlog

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
	"google.golang.org/grpc/credentials"
)

// IngestAudience is the JWT audience audit-writer verifies on every ingest
// call (ADR-0050 Decision 5). It is deliberately not the gateway audience
// the sender's other service-to-service calls use, so a token that reaches
// the writer is useless against IAM Admin. It must stay equal to
// hydralogin.AuditIngestAudience (the audience IAM Admin lets a trusted
// system service's Hydra client request) and audit-writer's default
// AUDIT_WRITER_JWT_AUDIENCE.
const IngestAudience = "minerva-audit-ingest"

// tokenRequestTimeout bounds each request to the token endpoint. The token
// source holds a lock while it fetches, so without a bound one hung Hydra
// would block every ingest RPC behind it. A var only so tests can shorten it.
var tokenRequestTimeout = 10 * time.Second

// NewIngestCredentials returns the per-RPC credentials to pass to Dial via
// grpc.WithPerRPCCredentials: every call carries a bearer token the sender's
// own Hydra client obtains through the Client Credentials Grant for
// IngestAudience. It is a second token source, separate from the one the
// sender uses for the gateway audience, and the token is cached and renewed
// on expiry rather than requested per call.
//
// ctx is used for the token endpoint's HTTP requests for the lifetime of the
// returned credentials, so pass a context that lives as long as the client
// (not a request context). Those requests time out after tokenRequestTimeout
// unless ctx already carries its own client (oauth2.HTTPClient). A token
// endpoint failure - for example Hydra refusing the audience because the
// service is not, or is no longer, a registered trusted system service -
// fails the RPC with no metadata rather than sending an empty or stale
// bearer.
func NewIngestCredentials(ctx context.Context, tokenURL, clientID, clientSecret string) credentials.PerRPCCredentials {
	cfg := clientcredentials.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		TokenURL:     tokenURL,
		// Hydra registers these clients with client_secret_basic. Auto-detect
		// would retry a failed request as client_secret_post and surface
		// Hydra's invalid_client for that retry, hiding the original error.
		AuthStyle: oauth2.AuthStyleInHeader,
		// A fresh url.Values per call: the token source keeps EndpointParams
		// for its lifetime, so callers must never share one map.
		EndpointParams: url.Values{"audience": {IngestAudience}},
	}
	if _, ok := ctx.Value(oauth2.HTTPClient).(*http.Client); !ok {
		ctx = context.WithValue(ctx, oauth2.HTTPClient, &http.Client{Timeout: tokenRequestTimeout})
	}
	return bearerCredentials{tokenSource: cfg.TokenSource(ctx)}
}

// bearerCredentials attaches an oauth2 token to each call while tolerating
// plaintext transport: the platform's internal gRPC has no TLS yet
// (audit-log-design.md 3.1). google.golang.org/grpc/credentials/oauth can't
// be reused because its GetRequestMetadata unconditionally requires
// PrivacyAndIntegrity security, so every RPC over a plaintext connection
// would fail (the same reason cmd/project-admin has its own insecureOAuth).
type bearerCredentials struct {
	tokenSource oauth2.TokenSource
}

func (c bearerCredentials) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	token, err := c.tokenSource.Token()
	if err != nil {
		return nil, fmt.Errorf("auditlog: obtain ingest token: %w", err)
	}
	return map[string]string{"authorization": token.Type() + " " + token.AccessToken}, nil
}

func (bearerCredentials) RequireTransportSecurity() bool { return false }
