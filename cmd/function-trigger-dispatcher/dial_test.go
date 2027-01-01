package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"github.com/lon9/minerva/pkg/platformtls/platformtlstest"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

type fakePubSub struct {
	pubsubv1.UnimplementedPubSubServiceServer
	authorization chan []string
}

func (f fakePubSub) ListTopics(ctx context.Context, _ *pubsubv1.ListTopicsRequest) (*pubsubv1.ListTopicsResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	f.authorization <- md.Get("authorization")
	return &pubsubv1.ListTopicsResponse{}, nil
}

// From a workload cluster both the token request and the PubSub calls are TLS on the Platform's
// workload entryPoint, certified by the installation's private CA.
func TestDialPubSub_withThePlatformCAFetchesTheTokenAndCallsOverTLS(t *testing.T) {
	// Arrange
	hydra, caFile := platformtlstest.Server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-tls", "token_type": "Bearer", "expires_in": 3600})
	}))
	fake := fakePubSub{authorization: make(chan []string, 1)}
	addr := platformtlstest.GRPC(t, hydra, func(s *grpc.Server) { pubsubv1.RegisterPubSubServiceServer(s, fake) })
	cfg := config{PubSubAddr: addr, HydraTokenURL: hydra.URL, HydraClientID: "id", HydraClientSecret: "secret", PlatformCAFile: caFile}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Act
	client, err := dialPubSub(ctx, cfg)
	require.NoError(t, err)
	_, err = client.ListTopics(ctx, &pubsubv1.ListTopicsRequest{ProjectId: "p"})

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"Bearer tok-tls"}, <-fake.authorization)
}

// A CA file that cannot establish trust must stop the start, not leave the process on plaintext.
func TestDialPubSub_rejectsACAFileThatCannotBeRead(t *testing.T) {
	_, err := dialPubSub(context.Background(), config{PlatformCAFile: "/nonexistent/ca.crt"})
	require.ErrorContains(t, err, "read CA file")
}

// firstByte dials a listener that sends nothing and returns the first byte the client writes, or
// false if it writes nothing (an ordinary NATS client waits for the server's INFO).
func firstByte(t *testing.T, scheme string, tlsFirst bool) (byte, bool) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	got := make(chan []byte, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			got <- nil
			return
		}
		defer conn.Close()
		_ = conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		b := make([]byte, 1)
		if _, err := io.ReadFull(conn, b); err != nil {
			got <- nil
			return
		}
		got <- b
	}()
	conn, err := natsDialer(tlsFirst)(scheme+"://"+listener.Addr().String(), "jwt", "_INBOX.x",
		nats.SignatureHandler(func([]byte) ([]byte, error) { return nil, nil }))
	if err == nil {
		conn.Close()
	}
	b := <-got
	if len(b) == 0 {
		return 0, false
	}
	return b[0], true
}

// Traefik routes the tenant NATS by SNI, which only a client that opens with TLS sends.
func TestNATSDialer_opensWithTheTLSHandshakeWhenToldTo(t *testing.T) {
	const tlsHandshakeRecord = 0x16

	b, wrote := firstByte(t, "tls", true)

	require.True(t, wrote, "the client sent nothing: it is waiting for the server's INFO")
	require.Equal(t, byte(tlsHandshakeRecord), b)
}

func TestNATSDialer_waitsForTheServerByDefault(t *testing.T) {
	_, wrote := firstByte(t, "nats", false)

	require.False(t, wrote)
}
