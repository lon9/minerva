package platformevents

import (
	"context"
	"net/http"
	"time"

	"golang.org/x/oauth2"
	"google.golang.org/grpc/credentials"

	"github.com/lon9/minerva/pkg/svcauth"
)

// IngestAudience is the JWT audience notification-worker verifies on every
// ingest call (mirrors ADR-0050 Decision 5 for the Audit Log Service). It is
// deliberately not the gateway audience the sender's other service-to-service
// calls use, so a token that reaches notification-worker is useless against
// IAM Admin.
const IngestAudience = "minerva-notification-ingest"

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
// unless ctx already carries its own client (oauth2.HTTPClient).
func NewIngestCredentials(ctx context.Context, tokenURL, clientID, clientSecret string) credentials.PerRPCCredentials {
	if _, ok := ctx.Value(oauth2.HTTPClient).(*http.Client); !ok {
		ctx = context.WithValue(ctx, oauth2.HTTPClient, &http.Client{Timeout: tokenRequestTimeout})
	}
	return svcauth.Credentials(ctx, tokenURL, clientID, clientSecret, IngestAudience)
}
