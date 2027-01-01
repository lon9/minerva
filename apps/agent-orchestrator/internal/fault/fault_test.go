package fault

import (
	"errors"
	"fmt"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestKindOf(t *testing.T) {
	plain := errors.New("x")
	for name, c := range map[string]struct {
		err  error
		want Kind
	}{
		"nil":                      {nil, Permanent},
		"unknown":                  {plain, Permanent},
		"wrapped mark":             {fmt.Errorf("a: %w", Mark(plain, Temporary)), Temporary},
		"the outermost mark wins":  {Mark(fmt.Errorf("a: %w", Mark(plain, Temporary)), Permanent), Permanent},
		"joined":                   {errors.Join(plain, Mark(plain, Credential)), Credential},
		"platform is away":         {fmt.Errorf("a: %w", status.Error(codes.Unavailable, "x")), Temporary},
		"identity not renewed yet": {status.Error(codes.Unauthenticated, "x"), Temporary},
		"platform refuses":         {status.Error(codes.PermissionDenied, "x"), Credential},
		"platform: bad request":    {status.Error(codes.InvalidArgument, "x"), Permanent},
	} {
		if got := KindOf(c.err); got != c.want {
			t.Errorf("%s: kind = %d, want %d", name, got, c.want)
		}
	}
	if Mark(nil, Temporary) != nil {
		t.Error("marking nil made an error")
	}
}

func TestOfHTTPStatus(t *testing.T) {
	for code, want := range map[int]Kind{400: Permanent, 401: Credential, 403: Credential, 404: Permanent, 429: Temporary, 503: Temporary} {
		if got := OfHTTPStatus(code); got != want {
			t.Errorf("%d: kind = %d, want %d", code, got, want)
		}
	}
}
