package kubeerr_test

import (
	"errors"
	"fmt"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/lon9/minerva/pkg/kubeerr"
)

func TestTransient(t *testing.T) {
	gr := schema.GroupResource{Group: "paas.minerva.dev", Resource: "builds"}
	cases := map[string]struct {
		err  error
		want bool
	}{
		"etcd timeout answered as 500": {apierrors.NewInternalError(errors.New("etcdserver: request timed out")), true},
		"server timeout":               {apierrors.NewServerTimeout(gr, "get", 1), true},
		"gateway timeout":              {apierrors.NewTimeoutError("timeout", 1), true},
		"service unavailable":          {apierrors.NewServiceUnavailable("shutting down"), true},
		"throttled":                    {apierrors.NewTooManyRequests("slow down", 1), true},
		"wrapped":                      {fmt.Errorf("get build: %w", apierrors.NewServiceUnavailable("x")), true},
		"not found":                    {apierrors.NewNotFound(gr, "bld-1"), false},
		"forbidden":                    {apierrors.NewForbidden(gr, "bld-1", errors.New("rbac")), false},
		"any other error":              {errors.New("boom"), false},
		"nil":                          {nil, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := kubeerr.Transient(tc.err); got != tc.want {
				t.Errorf("Transient(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
