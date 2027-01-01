package function_test

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/services/function"

	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

type fakeInvoker struct {
	res   function.InvokeResult
	err   error
	got   function.InvokeInput
	calls int
}

func (f *fakeInvoker) Invoke(_ context.Context, in function.InvokeInput) (function.InvokeResult, error) {
	f.calls++
	f.got = in
	return f.res, f.err
}

func invokeRequest(mutate func(*functionv1.InvokeFunctionRequest)) *functionv1.InvokeFunctionRequest {
	msg := &functionv1.InvokeFunctionRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, FunctionId: testFunction,
		Method: "POST", Path: "/hello?x=1", Headers: map[string]string{"Content-Type": "application/json"}, Body: []byte(`{}`),
	}
	if mutate != nil {
		mutate(msg)
	}
	req := withCaller(msg)
	connecttest.Header(req).Set("Authorization", "Bearer caller-token")
	return req
}

func iamFunction() *paasv1beta1.Function {
	fn := sampleFunction()
	fn.Spec.Invocation.Auth = paasv1beta1.FunctionAuthIAM
	return fn
}

func TestServer_InvokeFunction_ChecksInvokePermissionBeforeTouchingAnything(t *testing.T) {
	// Arrange
	ops := &fakeFunctionOps{fn: iamFunction()}
	inv := &fakeInvoker{}
	authz := authztest.NewDenyAllPermissionChecker()
	s := function.NewServer(ops, authz, function.WithInvoker(inv))

	// Act
	_, err := s.InvokeFunction(connecttest.WithRequest(t, context.Background(), invokeRequest(nil)))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Equal(t, "function.functions.invoke", authz.GotPermissionKey)
	require.Equal(t, testProject, authz.GotProjectID)
	require.Zero(t, ops.calls)
	require.Zero(t, inv.calls)
}

func TestServer_InvokeFunction_IsFailedPreconditionWithoutAnInvoker(t *testing.T) {
	// Arrange
	s := function.NewServer(&fakeFunctionOps{fn: iamFunction()}, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.InvokeFunction(connecttest.WithRequest(t, context.Background(), invokeRequest(nil)))

	// Assert
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}

func TestServer_InvokeFunction_ForwardsCallersTokenToTheFunctionsOwnHostname(t *testing.T) {
	// Arrange
	fn := iamFunction()
	fn.Spec.TimeoutSeconds = 60
	ops := &fakeFunctionOps{fn: fn}
	inv := &fakeInvoker{res: function.InvokeResult{StatusCode: 500, Headers: map[string]string{"X-A": "b"}, Body: []byte("boom"), Truncated: true, Duration: 12 * time.Millisecond}}
	s := function.NewServer(ops, authztest.NewAllowAllPermissionChecker(), function.WithInvoker(inv))

	// Act
	resp, err := s.InvokeFunction(connecttest.WithRequest(t, context.Background(), invokeRequest(func(m *functionv1.InvokeFunctionRequest) {
		m.Headers = map[string]string{
			"Content-Type": "application/json", "Authorization": "Bearer attacker", "Host": "evil.test",
			"X-Minerva-Principal-Id": "admin", "Connection": "close",
		}
	})))

	// Assert: a non-2xx answer is data, not an RPC error
	require.NoError(t, err)
	require.Equal(t, int32(500), resp.GetStatusCode())
	require.Equal(t, []byte("boom"), resp.GetBody())
	require.True(t, resp.GetTruncated())
	require.Equal(t, int64(12), resp.GetDurationMs())
	require.Equal(t, "b", resp.GetHeaders()["X-A"])
	// Assert: destination and credentials are the RPC's, not the caller's
	require.Equal(t, testProject, ops.gotProject)
	require.Equal(t, testFunction, ops.gotFunctionID)
	require.Equal(t, "thumbs-abc123.apps.example.test", inv.got.Hostname)
	require.Equal(t, "Bearer caller-token", inv.got.Authorization)
	require.Equal(t, map[string]string{"Content-Type": "application/json"}, inv.got.Headers)
	require.Equal(t, "/hello?x=1", inv.got.Path)
	require.Equal(t, 90*time.Second, inv.got.Timeout, "function timeout plus the cold-start margin")
}

func TestServer_InvokeFunction_SendsNoTokenToAPublicFunction(t *testing.T) {
	// Arrange
	inv := &fakeInvoker{res: function.InvokeResult{StatusCode: 200}}
	s := function.NewServer(&fakeFunctionOps{fn: sampleFunction()}, authztest.NewAllowAllPermissionChecker(), function.WithInvoker(inv))

	// Act
	_, err := s.InvokeFunction(connecttest.WithRequest(t, context.Background(), invokeRequest(nil)))

	// Assert
	require.NoError(t, err)
	require.Empty(t, inv.got.Authorization)
}

func TestServer_InvokeFunction_RequiresABearerTokenForAnIAMFunction(t *testing.T) {
	// Arrange
	inv := &fakeInvoker{}
	s := function.NewServer(&fakeFunctionOps{fn: iamFunction()}, authztest.NewAllowAllPermissionChecker(), function.WithInvoker(inv))
	req := invokeRequest(nil)
	connecttest.Header(req).Del("Authorization")

	// Act
	_, err := s.InvokeFunction(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
	require.Zero(t, inv.calls)
}

func TestServer_InvokeFunction_RejectsAFunctionWithoutAHostname(t *testing.T) {
	// Arrange
	fn := iamFunction()
	fn.Status.Hostname = ""
	inv := &fakeInvoker{}
	s := function.NewServer(&fakeFunctionOps{fn: fn}, authztest.NewAllowAllPermissionChecker(), function.WithInvoker(inv))

	// Act
	_, err := s.InvokeFunction(connecttest.WithRequest(t, context.Background(), invokeRequest(nil)))

	// Assert
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	require.Zero(t, inv.calls)
}

func TestServer_InvokeFunction_RejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*functionv1.InvokeFunctionRequest)
	}{
		{"unknown method", func(m *functionv1.InvokeFunctionRequest) { m.Method = "TRACE" }},
		{"empty method", func(m *functionv1.InvokeFunctionRequest) { m.Method = "" }},
		{"path without slash", func(m *functionv1.InvokeFunctionRequest) { m.Path = "hello" }},
		{"absolute url", func(m *functionv1.InvokeFunctionRequest) { m.Path = "https://evil.test/" }},
		{"protocol-relative", func(m *functionv1.InvokeFunctionRequest) { m.Path = "//evil.test/x" }},
		{"userinfo trick", func(m *functionv1.InvokeFunctionRequest) { m.Path = "@evil.test/" }},
		{"fragment", func(m *functionv1.InvokeFunctionRequest) { m.Path = "/a#b" }},
		{"control character", func(m *functionv1.InvokeFunctionRequest) { m.Path = "/a\r\nHost: x" }},
		{"space", func(m *functionv1.InvokeFunctionRequest) { m.Path = "/a b" }},
		{"backslash", func(m *functionv1.InvokeFunctionRequest) { m.Path = "/\\evil" }},
		{"oversized body", func(m *functionv1.InvokeFunctionRequest) { m.Body = make([]byte, function.MaxInvokeRequestBodyBytes+1) }},
		{"bad header name", func(m *functionv1.InvokeFunctionRequest) { m.Headers = map[string]string{"bad name": "v"} }},
		{"bad header value", func(m *functionv1.InvokeFunctionRequest) { m.Headers = map[string]string{"X": "a\nb"} }},
		{"too many headers", func(m *functionv1.InvokeFunctionRequest) {
			m.Headers = map[string]string{}
			for i := range 51 {
				m.Headers["X-H"+strings.Repeat("a", i+1)] = "v"
			}
		}},
		{"oversized headers", func(m *functionv1.InvokeFunctionRequest) {
			m.Headers = map[string]string{"X": strings.Repeat("a", 17<<10)}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			inv := &fakeInvoker{}
			s := function.NewServer(&fakeFunctionOps{fn: iamFunction()}, authztest.NewAllowAllPermissionChecker(), function.WithInvoker(inv))

			// Act
			_, err := s.InvokeFunction(connecttest.WithRequest(t, context.Background(), invokeRequest(tc.mutate)))

			// Assert
			require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			require.Zero(t, inv.calls)
		})
	}
}

func TestServer_InvokeFunction_MapsDeliveryErrors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want connect.Code
	}{
		{"timeout", function.ErrInvokeTimeout, connect.CodeDeadlineExceeded},
		{"unreachable", errors.Join(function.ErrInvokeFailed, errors.New("dial tcp 10.0.0.1:443: refused")), connect.CodeUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s := function.NewServer(&fakeFunctionOps{fn: iamFunction()}, authztest.NewAllowAllPermissionChecker(),
				function.WithInvoker(&fakeInvoker{err: tc.err}))

			// Act
			_, err := s.InvokeFunction(connecttest.WithRequest(t, context.Background(), invokeRequest(nil)))

			// Assert: the internal address never reaches the caller
			require.Equal(t, tc.want, connect.CodeOf(err))
			require.NotContains(t, err.Error(), "10.0.0.1")
		})
	}
}

func TestServer_InvokeFunction_RecordsAnAuditEventWithoutQueryBodyOrHeaders(t *testing.T) {
	// Arrange
	rec := &captureRecorder{}
	inv := &fakeInvoker{res: function.InvokeResult{StatusCode: 404, Duration: 7 * time.Millisecond}}
	s := function.NewServer(&fakeFunctionOps{fn: iamFunction()}, authztest.NewAllowAllPermissionChecker(),
		function.WithInvoker(inv), function.WithAuditRecorder(rec))

	// Act
	_, err := s.InvokeFunction(connecttest.WithRequest(t, context.Background(), invokeRequest(func(m *functionv1.InvokeFunctionRequest) {
		m.Path = "/hello?secret=1"
		m.Body = []byte("sensitive")
	})))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	e := rec.events[0]
	require.Equal(t, "function.functions.invoke", e.Action)
	require.Equal(t, testFunction, e.ResourceID)
	require.Equal(t, testProject, e.ProjectID)
	meta := metadataOf(t, e)
	require.Equal(t, "/hello", meta["path"])
	require.Equal(t, "POST", meta["method"])
	require.Equal(t, "404", meta["status_code"])
	require.Equal(t, "7", meta["duration_ms"])
	require.NotContains(t, e.Metadata, "secret")
	require.NotContains(t, e.Metadata, "sensitive")
	require.NotContains(t, e.Metadata, "caller-token")
}

// startFunctionEndpoint stands in for Traefik's apps entrypoint.
func startFunctionEndpoint(t *testing.T, h http.HandlerFunc) *function.HTTPInvoker {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	pool := srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	// httptest's certificate is valid for example.com.
	return function.NewHTTPInvoker(srv.Listener.Addr().String(), &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12})
}

func TestHTTPInvoker_SendsTheRequestToTheFixedAddressWithTheFunctionsHostAndToken(t *testing.T) {
	// Arrange
	var gotHost, gotAuth, gotPath, gotQuery, gotMethod, gotBody, gotHeader string
	inv := startFunctionEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotHost, gotAuth, gotPath, gotQuery, gotMethod, gotBody, gotHeader = r.Host, r.Header.Get("Authorization"), r.URL.Path, r.URL.RawQuery, r.Method, string(b), r.Header.Get("X-Test")
		w.Header().Add("X-Out", "a")
		w.Header().Add("X-Out", "b")
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte("short and stout"))
	})

	// Act: example.com is the name in httptest's certificate
	res, err := inv.Invoke(context.Background(), function.InvokeInput{
		Method: "POST", Path: "/a/b?q=1", Headers: map[string]string{"X-Test": "yes"}, Body: []byte("payload"),
		Hostname: "example.com", Authorization: "Bearer tok", Timeout: 5 * time.Second,
	})

	// Assert
	require.NoError(t, err)
	require.Equal(t, 418, res.StatusCode)
	require.Equal(t, "short and stout", string(res.Body))
	require.False(t, res.Truncated)
	require.Equal(t, "a, b", res.Headers["X-Out"])
	require.Equal(t, "example.com", gotHost)
	require.Equal(t, "Bearer tok", gotAuth)
	require.Equal(t, "/a/b", gotPath)
	require.Equal(t, "q=1", gotQuery)
	require.Equal(t, "POST", gotMethod)
	require.Equal(t, "payload", gotBody)
	require.Equal(t, "yes", gotHeader)
}

func TestHTTPInvoker_SendsNoAuthorizationWhenNoneIsGiven(t *testing.T) {
	// Arrange
	var gotAuth string
	inv := startFunctionEndpoint(t, func(_ http.ResponseWriter, r *http.Request) { gotAuth = r.Header.Get("Authorization") })

	// Act
	_, err := inv.Invoke(context.Background(), function.InvokeInput{Method: "GET", Path: "/", Hostname: "example.com", Timeout: 5 * time.Second})

	// Assert
	require.NoError(t, err)
	require.Empty(t, gotAuth)
}

func TestHTTPInvoker_DoesNotFollowRedirects(t *testing.T) {
	// Arrange
	inv := startFunctionEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.test/", http.StatusFound)
	})

	// Act
	res, err := inv.Invoke(context.Background(), function.InvokeInput{Method: "GET", Path: "/", Hostname: "example.com", Timeout: 5 * time.Second})

	// Assert
	require.NoError(t, err)
	require.Equal(t, http.StatusFound, res.StatusCode)
	require.Equal(t, "https://evil.test/", res.Headers["Location"])
}

func TestHTTPInvoker_CutsTheResponseBodyAtTheLimit(t *testing.T) {
	// Arrange
	inv := startFunctionEndpoint(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, function.MaxInvokeResponseBodyBytes+10))
	})

	// Act
	res, err := inv.Invoke(context.Background(), function.InvokeInput{Method: "GET", Path: "/", Hostname: "example.com", Timeout: 5 * time.Second})

	// Assert
	require.NoError(t, err)
	require.Len(t, res.Body, function.MaxInvokeResponseBodyBytes)
	require.True(t, res.Truncated)
}

func TestHTTPInvoker_TimesOut(t *testing.T) {
	// Arrange
	inv := startFunctionEndpoint(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })

	// Act
	_, err := inv.Invoke(context.Background(), function.InvokeInput{Method: "GET", Path: "/", Hostname: "example.com", Timeout: 100 * time.Millisecond})

	// Assert
	require.ErrorIs(t, err, function.ErrInvokeTimeout)
}

func TestHTTPInvoker_RefusesACertificateItDoesNotTrust(t *testing.T) {
	// Arrange: no RootCAs configured, so the test server's certificate is unknown
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(srv.Close)
	inv := function.NewHTTPInvoker(srv.Listener.Addr().String(), &tls.Config{MinVersion: tls.VersionTLS12})

	// Act
	_, err := inv.Invoke(context.Background(), function.InvokeInput{Method: "GET", Path: "/", Hostname: "example.com", Timeout: 5 * time.Second})

	// Assert
	require.ErrorIs(t, err, function.ErrInvokeFailed)
}

func TestHTTPInvoker_RejectsAPathThatEscapesTheHostname(t *testing.T) {
	// Arrange
	inv := function.NewHTTPInvoker("127.0.0.1:1", nil)

	// Act
	_, err := inv.Invoke(context.Background(), function.InvokeInput{Method: "GET", Path: "@evil.test/", Hostname: "example.com", Timeout: time.Second})

	// Assert
	require.ErrorIs(t, err, function.ErrInvalidArgument)
}
