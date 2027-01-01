package secret_test

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	"github.com/lon9/minerva/sdk/go/secret"
)

type fakeServer struct {
	secretv1.UnimplementedSecretServiceServer
	value, failure string
	calls, adds    int
}

func (f *fakeServer) AccessSecretVersion(context.Context, *secretv1.AccessSecretVersionRequest) (*secretv1.AccessSecretVersionResponse, error) {
	f.calls++
	if f.failure != "" {
		return nil, status.Error(codes.Unavailable, f.failure)
	}
	return &secretv1.AccessSecretVersionResponse{Data: []byte(f.value), Version: 1}, nil
}

func (f *fakeServer) AddSecretVersion(context.Context, *secretv1.AddSecretVersionRequest) (*secretv1.SecretVersion, error) {
	f.adds++
	return nil, status.Error(codes.Unavailable, "try again")
}

func newTestClient(t *testing.T, srv secretv1.SecretServiceServer, opts ...secret.Option) *secret.Client {
	t.Helper()
	lis := bufconn.Listen(1024 * 1024)
	grpcSrv := grpc.NewServer()
	secretv1.RegisterSecretServiceServer(grpcSrv, srv)
	go func() { _ = grpcSrv.Serve(lis) }()
	t.Cleanup(grpcSrv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return secret.NewClient(conn, opts...)
}

func TestCacheGolden(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/secretcache.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Name  string `json:"name"`
			TTLMs int    `json:"ttlMs"`
			Steps []struct {
				AdvanceMs int    `json:"advanceMs"`
				Project   string `json:"project"`
				Name      string `json:"name"`
				Version   int32  `json:"version"`
				Server    struct{ Value, Error string }
				Expect    struct {
					Value string
					Error bool
				}
				Calls int
			}
		}
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			now := time.Unix(0, 0)
			srv := &fakeServer{}
			c := newTestClient(t, srv, secret.WithCacheTTL(time.Duration(tc.TTLMs)*time.Millisecond), secret.WithClock(func() time.Time { return now }))
			for i, step := range tc.Steps {
				now = now.Add(time.Duration(step.AdvanceMs) * time.Millisecond)
				srv.value, srv.failure = step.Server.Value, step.Server.Error

				res, err := c.AccessSecretVersion(context.Background(), step.Project, step.Name, step.Version)

				if (err != nil) != step.Expect.Error || string(res.GetData()) != step.Expect.Value || srv.calls != step.Calls {
					t.Fatalf("step %d: value=%q err=%v calls=%d, want value=%q error=%v calls=%d",
						i, res.GetData(), err, srv.calls, step.Expect.Value, step.Expect.Error, step.Calls)
				}
			}
		})
	}
}

func TestCachedValueCannotBeChangedByTheCaller(t *testing.T) {
	c := newTestClient(t, &fakeServer{value: "abc"})
	first, err := c.AccessSecretVersion(context.Background(), "p", "a", 0)
	if err != nil {
		t.Fatal(err)
	}
	first.Data[0] = 'X'
	second, err := c.AccessSecretVersion(context.Background(), "p", "a", 0)
	if err != nil {
		t.Fatal(err)
	}
	second.Data[1] = 'Y'
	third, _ := c.AccessSecretVersion(context.Background(), "p", "a", 0)

	if string(third.Data) != "abc" {
		t.Fatalf("cached value = %q, want abc", third.Data)
	}
}

func TestAddSecretVersionIsNotRetried(t *testing.T) {
	srv := &fakeServer{}
	c := newTestClient(t, srv)

	_, err := c.AddSecretVersion(context.Background(), "p", "sec-a", []byte("v"))

	if status.Code(err) != codes.Unavailable || srv.adds != 1 {
		t.Fatalf("err=%v attempts=%d, want one UNAVAILABLE attempt", err, srv.adds)
	}
}
