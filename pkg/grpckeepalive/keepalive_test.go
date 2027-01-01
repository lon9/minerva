package grpckeepalive

import (
	"context"
	"net"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"
)

// userTimeout connects a client to a real server and reads TCP_USER_TIMEOUT from its socket.
func userTimeout(t *testing.T, opts ...grpc.DialOption) time.Duration {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	conns := make(chan *net.TCPConn, 1)
	conn, err := grpc.NewClient("passthrough:///"+lis.Addr().String(), append(opts,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, addr string) (net.Conn, error) {
			c, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
			if err != nil {
				return nil, err
			}
			conns <- c.(*net.TCPConn)
			return c, nil
		}))...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn.Connect()
	for s := conn.GetState(); s != connectivity.Ready; s = conn.GetState() {
		if !conn.WaitForStateChange(ctx, s) {
			t.Fatalf("not connected: %s", s)
		}
	}
	raw, err := (<-conns).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var ms int
	var optErr error
	if err := raw.Control(func(fd uintptr) {
		ms, optErr = unix.GetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT)
	}); err != nil || optErr != nil {
		t.Fatal(err, optErr)
	}
	return time.Duration(ms) * time.Millisecond
}

func TestDialOptionBoundsHowLongTheKernelWaitsForASilentPeer(t *testing.T) {
	if got := userTimeout(t); got != 0 {
		t.Fatalf("without the option TCP_USER_TIMEOUT = %s, want the kernel's default", got)
	}
	if got := userTimeout(t, DialOption()); got != Timeout {
		t.Errorf("TCP_USER_TIMEOUT = %s, want %s", got, Timeout)
	}
}
