package application_test

import (
	"context"
	"strings"
	"testing"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

type proxyAppServer struct {
	applicationv1.UnimplementedApplicationServiceServer
	app *applicationv1.Application
}

func (s *proxyAppServer) GetApplication(context.Context, *applicationv1.GetApplicationRequest) (*applicationv1.Application, error) {
	return s.app, nil
}

func TestProxyRefusesApplicationsItCannotServe(t *testing.T) {
	cases := []struct {
		name, want string
		app        *applicationv1.Application
	}{
		{"worker", "no public URL", &applicationv1.Application{Kind: applicationv1.ApplicationKind_APPLICATION_KIND_WORKER}},
		{"not ready", "no hostname yet", &applicationv1.Application{Kind: applicationv1.ApplicationKind_APPLICATION_KIND_WEB}},
		{"public", "open https://a.apps.example.com directly", &applicationv1.Application{
			Kind: applicationv1.ApplicationKind_APPLICATION_KIND_WEB, Hostname: "a.apps.example.com",
			AccessAuth: applicationv1.ApplicationAuth_APPLICATION_AUTH_PUBLIC,
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, stdout := newTestFactory(t, &proxyAppServer{app: tc.app})

			err := execApplicationCommand(t, f, stdout, "applications", "proxy", appID, "--project", "p1", "--environment", "e1")

			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}
