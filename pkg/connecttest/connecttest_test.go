package connecttest_test

import (
	"context"
	"net/http"
	"testing"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/connecttest"
)

type ctxKey struct{}

func TestContextWith_carriesTheRequestHeadersAndTheBaseValues(t *testing.T) {
	// Arrange
	base := context.WithValue(context.Background(), ctxKey{}, "kept")
	h := http.Header{}
	h.Set("X-Probe", "yes")

	// Act
	ctx := connecttest.ContextWith(t, base, h)

	// Assert
	info, ok := connect.CallInfoForServerContext(ctx)
	if !ok {
		t.Fatal("the context carries no call")
	}
	if got := info.RequestHeader().Get("X-Probe"); got != "yes" {
		t.Errorf("request header = %q, want %q", got, "yes")
	}
	if got, _ := ctx.Value(ctxKey{}).(string); got != "kept" {
		t.Errorf("base value = %q, want %q", got, "kept")
	}
}

func TestProbe_reportsWhetherTheHandlerRan(t *testing.T) {
	// Arrange
	deny := func(next connect.ServerFunc) connect.ServerFunc {
		return func(context.Context, connect.Spec, connect.ServerStream) error {
			return connect.NewError(connect.CodePermissionDenied, "no")
		}
	}

	// Act
	ran, err := connecttest.Probe(t, "/t.v1.S/M", http.Header{}, deny)

	// Assert
	if ran || connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("ran = %v, err = %v, want a denied call", ran, err)
	}
}
