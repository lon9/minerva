package secret_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/otelconnect"
	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/lon9/minerva/db/secretrepo"
	"github.com/lon9/minerva/pkg/auditlog/auditlogtest"
	"github.com/lon9/minerva/pkg/authztest"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	"github.com/lon9/minerva/proto/paas/secret/v1/secretv1connect"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/secret"
)

const sentinel = "S3NT1NEL-VALUE"

// assertNoSentinel fails if the value shows up in any common rendering.
func assertNoSentinel(t *testing.T, where, got string) {
	t.Helper()
	for name, form := range map[string]string{
		"plain":  sentinel,
		"base64": base64.StdEncoding.EncodeToString([]byte(sentinel)),
		"hex":    hex.EncodeToString([]byte(sentinel)),
		"bytes":  strings.Trim(fmt.Sprint([]byte(sentinel)), "[]"), //nolint:staticcheck // the decimal byte list is the form under test
	} {
		require.NotContains(t, got, form, "%s leaked the value (%s)", where, name)
	}
}

func TestValueRendersRedacted(t *testing.T) {
	v := secret.NewValue([]byte(sentinel))
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	logger.Info("x", "value", v, "wrapped", struct{ V secret.Value }{v}, "ptr", &v)
	marshalled, err := json.Marshal(struct{ V secret.Value }{v})
	require.NoError(t, err)
	rendered := logs.String() + string(marshalled)
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
		rendered += fmt.Sprintf(verb, v) + fmt.Sprintf(verb, &v) + fmt.Sprintf(verb, struct{ v secret.Value }{v})
	}

	assertNoSentinel(t, "formatting", rendered)
	require.Equal(t, []byte(sentinel), v.Bytes())
}

// failingStore makes the write fail after the value was sealed, and the read
// return a ciphertext that cannot be opened.
type failingStore struct {
	*memStore
	failAdd, corrupt bool
}

func (f *failingStore) AddVersion(ctx context.Context, p, id string, limit int, seal secretrepo.SealFunc) (secretrepo.Version, error) {
	if f.failAdd {
		if _, err := seal(1); err != nil {
			return secretrepo.Version{}, err
		}
		return secretrepo.Version{}, errors.New("database exploded")
	}
	return f.memStore.AddVersion(ctx, p, id, limit, seal)
}

func (f *failingStore) GetForAccess(ctx context.Context, p, name string, version int32) (secretrepo.SealedVersion, error) {
	v, err := f.memStore.GetForAccess(ctx, p, name, version)
	if f.corrupt && err == nil {
		v.Sealed.Ciphertext = append([]byte{0}, v.Sealed.Ciphertext...)
	}
	return v, err
}

// A value is stored, read and made to fail over real HTTP; it must appear in no
// log line, span, error message or audit event.
func TestValueNeverReachesLogsTracesErrorsOrAudit(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	spans := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	interceptor, err := otelconnect.NewServerInterceptor(otelconnect.WithTracerProvider(provider))
	require.NoError(t, err)
	rec := &auditlogtest.Recorder{}
	store := &failingStore{memStore: newMemStore()}
	server := secret.NewServer(newService(t, store), authztest.NewAllowAllPermissionChecker(),
		secret.WithAuditRecorder(rec), secret.WithLogger(logger))
	mux := http.NewServeMux()
	srv2 := connect.NewServer(interceptor)
	secretv1connect.RegisterSecretServiceHandler(srv2, server)
	connecthttp.Mount(mux, srv2, secret.HandlerOptions(testLimits())...)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := secretv1connect.NewSecretServiceClient(connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL, connecthttp.WithReadMaxBytes(0))))
	ctx := context.Background()
	auth := func(h interface{ Set(key, value string) }) {
		h.Set(forwardauth.HeaderPrincipalType, "user")
		h.Set(forwardauth.HeaderPrincipalID, "user-1")
	}
	var errorsSeen strings.Builder
	call := func(err error) {
		if err != nil {
			errorsSeen.WriteString(err.Error() + "\n")
		}
	}
	create := &secretv1.CreateSecretRequest{ProjectId: testProject, Name: "s"}
	ctx, info := connect.NewClientContext(ctx)
	auth(info.RequestHeader())
	created, err := client.CreateSecret(ctx, create)
	require.NoError(t, err)
	add := func(value string) error {
		req := &secretv1.AddSecretVersionRequest{ProjectId: testProject, SecretId: created.GetSecretId(), Data: []byte(value)}
		ctx, info := connect.NewClientContext(ctx)
		auth(info.RequestHeader())
		_, err := client.AddSecretVersion(ctx, req)
		return err
	}
	var cacheControl string
	access := func(version int32) (*secretv1.AccessSecretVersionResponse, error) {
		req := &secretv1.AccessSecretVersionRequest{ProjectId: testProject, SecretName: "s", Version: version}
		ctx, info := connect.NewClientContext(ctx)
		auth(info.RequestHeader())
		res, err := client.AccessSecretVersion(ctx, req)
		cacheControl = info.ResponseHeader().Get("Cache-Control")
		return res, err
	}

	require.NoError(t, add(sentinel))
	got, err := access(0)
	require.NoError(t, err)
	require.Equal(t, sentinel, string(got.GetData()))
	require.Equal(t, "no-store", cacheControl)
	store.failAdd = true
	call(add(sentinel))
	store.failAdd = false
	call(add(sentinel + sentinel)) // too large for testLimits
	store.corrupt = true
	_, err = access(0)
	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
	call(err)

	traced, err := json.Marshal(tracetest.SpanStubsFromReadOnlySpans(spans.Ended()))
	require.NoError(t, err)
	require.NotEmpty(t, spans.Ended())
	require.NotContains(t, string(traced), "message.uncompressed_size", "the value's length must not be traced")
	require.Contains(t, logs.String(), "database exploded", "the failure itself is logged")
	assertNoSentinel(t, "logs", logs.String())
	assertNoSentinel(t, "traces", string(traced))
	assertNoSentinel(t, "errors", errorsSeen.String())
	assertNoSentinel(t, "audit", fmt.Sprintf("%+v", rec.Events))
}

// AccessSecretVersion must be POST only: a GET puts the request in URLs and
// lets intermediaries cache the response.
func TestAccessRefusesConnectGet(t *testing.T) {
	server := secret.NewServer(newService(t, newMemStore()), authztest.NewAllowAllPermissionChecker())
	mux := http.NewServeMux()
	srv2 := connect.NewServer()
	secretv1connect.RegisterSecretServiceHandler(srv2, server)
	connecthttp.Mount(mux, srv2, secret.HandlerOptions(testLimits())...)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	res, err := srv.Client().Get(srv.URL + secretv1connect.SecretServiceAccessSecretVersionProcedure + "?encoding=json&message=%7B%7D")

	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, http.StatusMethodNotAllowed, res.StatusCode)
}

func TestOversizedRequestsAreRefusedBeforeDecoding(t *testing.T) {
	store := newMemStore()
	server := secret.NewServer(newService(t, store), authztest.NewAllowAllPermissionChecker())
	mux := http.NewServeMux()
	srv2 := connect.NewServer()
	secretv1connect.RegisterSecretServiceHandler(srv2, server)
	connecthttp.Mount(mux, srv2, secret.HandlerOptions(testLimits())...)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := secretv1connect.NewSecretServiceClient(connect.NewClient(connecthttp.NewTransport(srv.Client(), srv.URL, connecthttp.WithReadMaxBytes(0))))

	_, err := client.AddSecretVersion(context.Background(), request(&secretv1.AddSecretVersionRequest{ProjectId: testProject, Data: make([]byte, 1<<20)}))

	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(err))
	require.Zero(t, store.calls)
}
