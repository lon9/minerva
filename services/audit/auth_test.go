package audit

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/pkg/tokenverify"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

const (
	testIssuer         = "http://hydra.test/"
	testIngestAudience = "minerva-audit-ingest"
)

// authHarness runs the ingest auth interceptor against a real
// tokenverify.Verifier (real RSA signatures), so a token the verifier would
// refuse is refused here too, not just by a fake.
type authHarness struct {
	t       *testing.T
	key     *rsa.PrivateKey
	metrics *fakeMetrics
	intercp grpc.UnaryServerInterceptor
	logs    bytes.Buffer // what the interceptor logged at the default (Info) level

	handlerCalls int
	handlerReq   any
}

func newAuthHarness(t *testing.T) *authHarness {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	verifier := tokenverify.NewVerifier(tokenverify.Config{
		Keyfunc:           func(*jwt.Token) (any, error) { return &key.PublicKey, nil },
		Issuer:            testIssuer,
		Audience:          testIngestAudience,
		AllowedAlgorithms: []string{"RS256"},
	})
	h := &authHarness{t: t, key: key, metrics: &fakeMetrics{}}
	h.intercp = NewIngestAuthInterceptor(verifier, h.metrics, slog.New(slog.NewJSONHandler(&h.logs, nil)))
	return h
}

// token signs a token with h.key. mutate edits the claims (the "ext" map holds
// the IAM principal and ADR-0049 status claims) before signing.
func (h *authHarness) token(mutate func(claims jwt.MapClaims, ext map[string]any)) string {
	h.t.Helper()
	ext := map[string]any{
		"principal_type":         "service_account",
		"principal_id":           "sa-project",
		"trusted_system_service": true,
		"service_name":           "project",
	}
	claims := jwt.MapClaims{
		"iss": testIssuer,
		"aud": []string{testIngestAudience},
		"sub": "sa-project",
		"exp": time.Now().Add(time.Hour).Unix(),
		"ext": ext,
	}
	if mutate != nil {
		mutate(claims, ext)
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(h.key)
	if err != nil {
		h.t.Fatalf("sign token: %v", err)
	}
	return signed
}

func (h *authHarness) handler(_ context.Context, req any) (any, error) {
	h.handlerCalls++
	h.handlerReq = req
	return &auditv1.RecordEventsResponse{}, nil
}

// call invokes the interceptor as gRPC would, with authorization set to
// header (skipped when empty).
func (h *authHarness) call(header string, req any) error {
	h.t.Helper()
	ctx := context.Background()
	if header != "" {
		ctx = metadata.NewIncomingContext(ctx, metadata.Pairs("authorization", header))
	}
	_, err := h.intercp(ctx, req, &grpc.UnaryServerInfo{FullMethod: "/paas.audit.v1.AuditIngestService/RecordEvents"}, h.handler)
	return err
}

func requestFrom(sources ...string) *auditv1.RecordEventsRequest {
	req := &auditv1.RecordEventsRequest{}
	for i, s := range sources {
		req.Events = append(req.Events, eventWith(i+1, func(e *auditv1.AuditEvent) { e.SourceService = s }))
	}
	return req
}

func (h *authHarness) requireCode(err error, want codes.Code) {
	h.t.Helper()
	if got := status.Code(err); got != want {
		h.t.Fatalf("code = %v (err %v), want %v", got, err, want)
	}
	if h.handlerCalls != 0 {
		h.t.Fatalf("handler ran %d times for a refused call, want 0", h.handlerCalls)
	}
}

func TestIngestAuthAdmitsATrustedServiceSendingItsOwnEvents(t *testing.T) {
	// Arrange
	h := newAuthHarness(t)
	req := requestFrom("project", "project")

	// Act
	err := h.call("Bearer "+h.token(nil), req)

	// Assert
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if h.handlerCalls != 1 || h.handlerReq != any(req) {
		t.Errorf("handler calls = %d, want 1 with the original request", h.handlerCalls)
	}
}

func TestIngestAuthAdmitsAnEmptyRequestFromATrustedService(t *testing.T) {
	// Arrange
	h := newAuthHarness(t)

	// Act
	err := h.call("Bearer "+h.token(nil), &auditv1.RecordEventsRequest{})

	// Assert: an empty batch has no source to contradict; the handler decides.
	if err != nil || h.handlerCalls != 1 {
		t.Fatalf("err = %v, handler calls = %d, want nil and 1", err, h.handlerCalls)
	}
}

func TestIngestAuthRefusesCallsWithoutAUsableBearerToken(t *testing.T) {
	cases := map[string]string{
		"no authorization header": "",
		"basic scheme":            "Basic dXNlcjpwYXNz",
		"empty bearer":            "Bearer ",
		"bearer without token":    "Bearer",
		"garbage token":           "Bearer not-a-jwt",
	}
	for name, header := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h := newAuthHarness(t)

			// Act
			err := h.call(header, requestFrom("project"))

			// Assert
			h.requireCode(err, codes.Unauthenticated)
		})
	}
}

func TestIngestAuthCountsWhyACallWasRefused(t *testing.T) {
	// Arrange
	h := newAuthHarness(t)

	// Act
	_ = h.call("", requestFrom("project"))
	_ = h.call("Bearer not-a-jwt", requestFrom("project"))

	// Assert
	if got := h.metrics.authRejectedFor("missing_token"); got != 1 {
		t.Errorf("missing_token = %d, want 1", got)
	}
	if got := h.metrics.authRejectedFor("invalid_token"); got != 1 {
		t.Errorf("invalid_token = %d, want 1", got)
	}
}

func TestIngestAuthRefusesTokensTheVerifierRejects(t *testing.T) {
	cases := map[string]func(claims jwt.MapClaims, ext map[string]any){
		"expired": func(c jwt.MapClaims, _ map[string]any) {
			c["exp"] = time.Now().Add(-time.Minute).Unix()
		},
		// The gateway audience is what tenant-facing tokens carry; ADR-0050
		// Decision 5 keeps it out of the writer.
		"gateway audience": func(c jwt.MapClaims, _ map[string]any) {
			c["aud"] = []string{"minerva-gateway"}
		},
		"wrong issuer": func(c jwt.MapClaims, _ map[string]any) {
			c["iss"] = "http://evil.test/"
		},
		"missing principal": func(_ jwt.MapClaims, ext map[string]any) {
			delete(ext, "principal_id")
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h := newAuthHarness(t)

			// Act
			err := h.call("Bearer "+h.token(mutate), requestFrom("project"))

			// Assert
			h.requireCode(err, codes.Unauthenticated)
			if got := h.metrics.authRejectedFor("invalid_token"); got != 1 {
				t.Errorf("invalid_token = %d, want 1", got)
			}
		})
	}
}

func TestIngestAuthRefusesATokenSignedByAnotherKey(t *testing.T) {
	// Arrange
	h := newAuthHarness(t)
	other := newAuthHarness(t)

	// Act
	err := h.call("Bearer "+other.token(nil), requestFrom("project"))

	// Assert
	h.requireCode(err, codes.Unauthenticated)
}

func TestIngestAuthRefusesAuthenticatedCallersThatAreNotTrustedSystemServices(t *testing.T) {
	cases := map[string]func(claims jwt.MapClaims, ext map[string]any){
		// A tenant can name its own service account "project"; the name alone is
		// never evidence (ADR-0049). Without trusted_system_service the claim is
		// ignored.
		"tenant service account naming itself project": func(_ jwt.MapClaims, ext map[string]any) {
			delete(ext, "trusted_system_service")
		},
		"trusted flag explicitly false": func(_ jwt.MapClaims, ext map[string]any) {
			ext["trusted_system_service"] = false
		},
		"trusted flag with the wrong type": func(_ jwt.MapClaims, ext map[string]any) {
			ext["trusted_system_service"] = "true"
		},
		"trusted service without a name": func(_ jwt.MapClaims, ext map[string]any) {
			delete(ext, "service_name")
		},
		"operator user": func(_ jwt.MapClaims, ext map[string]any) {
			ext["principal_type"] = "user"
			ext["principal_id"] = "user-1"
			ext["is_operator"] = true
			delete(ext, "trusted_system_service")
			delete(ext, "service_name")
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h := newAuthHarness(t)

			// Act
			err := h.call("Bearer "+h.token(mutate), requestFrom("project"))

			// Assert
			h.requireCode(err, codes.PermissionDenied)
			if got := h.metrics.authRejectedFor("not_trusted_service"); got != 1 {
				t.Errorf("not_trusted_service = %d, want 1", got)
			}
		})
	}
}

func TestIngestAuthRefusesWholeRequestsWhoseSourceServiceIsNotTheAuthenticatedService(t *testing.T) {
	cases := map[string]*auditv1.RecordEventsRequest{
		"another service's name":            requestFrom("iam-admin"),
		"one forged event among genuine":    requestFrom("project", "iam-admin", "project"),
		"empty source_service":              requestFrom(""),
		"different case":                    requestFrom("Project"),
		"name with trailing whitespace":     requestFrom("project "),
		"a name that only has it as prefix": requestFrom("project-x"),
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h := newAuthHarness(t)

			// Act
			err := h.call("Bearer "+h.token(nil), req)

			// Assert: nothing in the request reaches the handler, so no event of
			// the batch is recorded under a forged identity.
			h.requireCode(err, codes.PermissionDenied)
			if got := h.metrics.authRejectedFor("source_mismatch"); got != 1 {
				t.Errorf("source_mismatch = %d, want 1", got)
			}
		})
	}
}

func TestIngestAuthErrorsNeverEchoTheTokenOrTheClaimedNames(t *testing.T) {
	// Arrange
	h := newAuthHarness(t)
	token := h.token(nil)

	// Act
	errs := []error{
		h.call("Bearer "+token+"x", requestFrom("project")),
		h.call("Bearer "+token, requestFrom("secret-victim-service")),
	}

	// Assert
	for _, err := range errs {
		msg := err.Error()
		if strings.Contains(msg, token) || strings.Contains(msg, "secret-victim-service") || strings.Contains(msg, "project") {
			t.Errorf("error %q leaks the token or a service name", msg)
		}
	}
}

// Anyone who can reach the port can present garbage tokens, so refusing them
// must not write a log line each: the invalid_token counter is the visibility,
// and Debug carries the reason when someone is diagnosing a misconfigured sender.
func TestIngestAuthDoesNotLogEveryUnauthenticatedCallAtWarn(t *testing.T) {
	// Arrange
	h := newAuthHarness(t)

	// Act
	_ = h.call("Bearer not-a-jwt", requestFrom("project"))
	_ = h.call("Bearer "+h.token(func(c jwt.MapClaims, _ map[string]any) { c["aud"] = []string{"minerva-gateway"} }), requestFrom("project"))
	_ = h.call("", requestFrom("project"))

	// Assert
	if got := h.logs.String(); got != "" {
		t.Errorf("unauthenticated calls logged at Info or above: %s", got)
	}
	if got := h.metrics.authRejectedFor("invalid_token"); got != 2 {
		t.Errorf("invalid_token = %d, want 2 (the counter is what stays visible)", got)
	}
}

// The source_service check only understands RecordEventsRequest. A request of
// any other type reaching the interceptor (a second RPC added later) has not
// been checked, so it is refused rather than passed on as if it had.
func TestIngestAuthRefusesRequestTypesItCannotCheckTheSourceOf(t *testing.T) {
	// Arrange
	h := newAuthHarness(t)

	// Act
	err := h.call("Bearer "+h.token(nil), &auditv1.RecordEventsResponse{})

	// Assert
	h.requireCode(err, codes.PermissionDenied)
	if got := h.metrics.authRejectedFor("unsupported_request"); got != 1 {
		t.Errorf("unsupported_request = %d, want 1", got)
	}
}

func TestNewIngestAuthInterceptorRequiresAVerifier(t *testing.T) {
	// Arrange / Act
	defer func() {
		// Assert: a writer wired without a verifier must not start, rather than
		// silently accept unauthenticated ingest.
		if recover() == nil {
			t.Fatal("NewIngestAuthInterceptor(nil, ...) did not panic")
		}
	}()
	NewIngestAuthInterceptor(nil, &fakeMetrics{}, nil)
}

// A per-cluster service account (ADR-0098) has a service group but no service
// name; its events are attributed to the group, as in services/notification.
func TestIngestAuthAttributesAGroupOnlyServiceAccountToItsGroup(t *testing.T) {
	groupOnly := func(_ jwt.MapClaims, ext map[string]any) {
		delete(ext, "service_name")
		ext["service_group"] = "build"
	}
	t.Run("admits events sourced from the group", func(t *testing.T) {
		h := newAuthHarness(t)

		err := h.call("Bearer "+h.token(groupOnly), requestFrom("build"))

		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if h.handlerCalls != 1 {
			t.Fatalf("handler calls = %d, want 1", h.handlerCalls)
		}
	})
	t.Run("refuses events sourced from another name", func(t *testing.T) {
		h := newAuthHarness(t)

		err := h.call("Bearer "+h.token(groupOnly), requestFrom("iam-admin"))

		h.requireCode(err, codes.PermissionDenied)
		if got := h.metrics.authRejectedFor("source_mismatch"); got != 1 {
			t.Errorf("source_mismatch = %d, want 1", got)
		}
	})
}

func TestIngestAuthPrefersTheServiceNameOverTheGroup(t *testing.T) {
	h := newAuthHarness(t)
	tok := h.token(func(_ jwt.MapClaims, ext map[string]any) { ext["service_group"] = "other" })

	err := h.call("Bearer "+tok, requestFrom("other"))

	h.requireCode(err, codes.PermissionDenied)
}
