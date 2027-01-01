package main

import (
	"context"
	"fmt"
	"slices"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	paas "github.com/lon9/minerva/sdk/go"
	engine "github.com/lon9/minerva/sdk/go/manifest"
	"github.com/lon9/minerva/services/manifest"
)

// gatewayBackends reaches the control plane through the public gateway with
// the caller's own token, so every service authorises and audits the caller.
type gatewayBackends struct {
	host   string
	limits manifest.Limits
}

var _ manifest.Backends = gatewayBackends{}

func (g gatewayBackends) ForToken(ctx context.Context, token string) (manifest.Backend, error) {
	c, err := paas.NewClient(ctx, paas.WithEndpoint(g.host), paas.WithStaticToken(token))
	if err != nil {
		return manifest.Backend{}, fmt.Errorf("dial gateway: %w", err)
	}
	return manifest.Backend{
		Lookup: engine.ProjectLookup{Client: c.Project},
		Finder: engine.ClientFinder{
			Project: c.Project, Application: c.Application, Function: c.Function, Database: c.Database, KV: c.KV,
			PubSub: c.PubSub, Storage: c.Storage, Routing: c.Routing, Config: c.Config, Secret: c.Secret, Build: c.Build, Release: c.Release, IAM: c.IAM,
		},
		Executor: engine.ClientExecutor{
			Project: c.Project, Application: c.Application, Function: c.Function, Database: c.Database, KV: c.KV,
			PubSub: c.PubSub, Storage: c.Storage, Routing: c.Routing, Config: c.Config, Secret: c.Secret, Build: c.Build, Releases: c.Release,
			BuildPoll: g.limits.PollInterval, IAM: c.IAM,
		},
		Services: serviceStates{c.Project},
		Close:    func() { _ = c.Close() },
	}, nil
}

// enablement is the part of the project client serviceStates needs.
type enablement interface {
	ListAvailableServices(ctx context.Context, projectID string) ([]*projectv1.AvailableService, error)
	ListEnabledServices(ctx context.Context, projectID string) ([]*projectv1.EnabledService, error)
}

type serviceStates struct{ client enablement }

// DisabledServices returns those of needed that the Project could enable and
// has not. A service that is not in the list of enableable ones is always on.
func (s serviceStates) DisabledServices(ctx context.Context, projectID string, needed []string) ([]string, error) {
	available, err := s.client.ListAvailableServices(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("list available services: %w", err)
	}
	enabled, err := s.client.ListEnabledServices(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("list enabled services: %w", err)
	}
	var out []string
	for _, name := range needed {
		optIn := slices.ContainsFunc(available, func(a *projectv1.AvailableService) bool { return a.GetServiceName() == name })
		on := slices.ContainsFunc(enabled, func(e *projectv1.EnabledService) bool { return e.GetServiceName() == name })
		if optIn && !on {
			out = append(out, name)
		}
	}
	return out, nil
}
