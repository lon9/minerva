package main

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/proto/paas/iam/v1/iamv1connect"
)

// fakeConnectAdminHandler answers GetCurrentUser only, to exercise the
// gRPC transport in isolation from any real business logic; every other
// RPC delegates to UnimplementedIamAdminServiceHandler.
type fakeConnectAdminHandler struct {
	iamv1connect.UnimplementedIamAdminServiceHandler
}

func (fakeConnectAdminHandler) GetCurrentUser(ctx context.Context, req *iamv1.GetCurrentUserRequest) (*iamv1.User, error) {
	return &iamv1.User{UserId: "user-1"}, nil
}

// startConnectServer starts admin's real Connect handler (as
// cmd/iam-admin/main.go wires it) on a loopback port, either plain HTTP/1.1
// (h2c=false, today's production wiring) or with h2c cleartext HTTP/2
// support (h2c=true, the fix), and returns its address. Extra opts (e.g. an
// OTel interceptor) are passed straight through to the handler, the same
// way main.go's real wiring does.
func startConnectServer(t *testing.T, useH2C bool, interceptors ...connect.ServerInterceptor) string {
	t.Helper()
	server := connect.NewServer(interceptors...)
	iamv1connect.RegisterIamAdminServiceHandler(server, fakeConnectAdminHandler{})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, server)

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}

	srv := &http.Server{Handler: mux}
	if useH2C {
		srv.Protocols = h2cProtocols()
	}
	go srv.Serve(lis)
	t.Cleanup(func() { srv.Close() })

	return lis.Addr().String()
}

// dialAndCallGetCurrentUser mirrors sdk/go.NewClient's real dial options
// (grpc.NewClient + insecure.NewCredentials(), sdk/go/client.go) - the
// same plaintext gRPC transport the actual CLI/SDK uses.
func dialAndCallGetCurrentUser(t *testing.T, addr string) error {
	t.Helper()
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("grpc.NewClient: %v", err)
	}
	defer conn.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err = iamv1.NewIamAdminServiceClient(conn).GetCurrentUser(ctx, &iamv1.GetCurrentUserRequest{})
	return err
}

func TestConnectHandler_withoutH2C_realGRPCClientCannotConnect(t *testing.T) {
	// Arrange: today's production wiring (cmd/iam-admin/main.go's plain
	// http.ListenAndServe, no h2c) - documents the gap this file's next
	// test closes, rather than silently relying on unverified behavior.
	addr := startConnectServer(t, false)

	// Act
	err := dialAndCallGetCurrentUser(t, addr)

	// Assert
	if err == nil {
		t.Fatal("expected a transport error calling real gRPC over plain HTTP/1.1 without h2c, got nil (if this now passes, connect-go added H2C-less gRPC support and the h2c wrapping this fix adds may be redundant)")
	}
}

func TestConnectHandler_withH2C_realGRPCClientSucceeds(t *testing.T) {
	// Arrange
	addr := startConnectServer(t, true)

	// Act
	err := dialAndCallGetCurrentUser(t, addr)

	// Assert
	if err != nil {
		t.Fatalf("GetCurrentUser over h2c: %v", err)
	}
}

// h2cProtocols makes a test server speak HTTP/1.1 and unencrypted HTTP/2 (prior knowledge), which is what
// gRPC clients dialling with insecure credentials need.
func h2cProtocols() *http.Protocols {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	return protocols
}
