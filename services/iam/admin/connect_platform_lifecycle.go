package admin

import (
	"context"

	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
)

// ListRegisteredServices returns every named registry row with its
// self-declared lifecycle (ADR-0075 Decision 2). Both an Operator (Operator
// Console's service graph, ADR-0077) and a trusted system service (Project
// Service's enablement checks and deletion cascade) may call it.
func (s *PlatformServer) ListRegisteredServices(ctx context.Context, req *iamv1.ListRegisteredServicesRequest) (*iamv1.ListRegisteredServicesResponse, error) {
	if err := s.requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	registered, err := s.trustedSystemServices.ListLifecycles(ctx)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	services := make([]*iamv1.RegisteredService, len(registered))
	for i, r := range registered {
		services[i] = &iamv1.RegisteredService{
			ServiceName:      r.ServiceName,
			OperatorEndpoint: r.OperatorEndpoint,
		}
		// A row that never declared a catalog (a kubelet pull credential, a
		// service that only authenticates) has an empty enablement; leave its
		// lifecycle unset so callers can tell it apart from a declared one.
		if r.Lifecycle.Enablement != "" {
			services[i].Lifecycle = lifecycleToProto(r.Lifecycle)
		}
	}
	return &iamv1.ListRegisteredServicesResponse{Services: services}, nil
}

// lifecycleToProto is the inverse of lifecycleFromProto.
func lifecycleToProto(l repo.ServiceLifecycle) *serviceoperatorv1.ServiceLifecycleSpec {
	spec := &serviceoperatorv1.ServiceLifecycleSpec{HandlesProjectDeletion: l.HandlesProjectDeletion, GrantableRoles: l.GrantableRoles, Description: l.Description}
	switch l.Enablement {
	case "ALWAYS_ON":
		spec.Enablement = serviceoperatorv1.Enablement_ENABLEMENT_ALWAYS_ON
	case "OPT_IN":
		spec.Enablement = serviceoperatorv1.Enablement_ENABLEMENT_OPT_IN
	}
	for _, d := range l.DependsOn {
		kind := serviceoperatorv1.ServiceDependency_KIND_HARD
		switch d.Kind {
		case "SOFT":
			kind = serviceoperatorv1.ServiceDependency_KIND_SOFT
		case "CLEANUP":
			kind = serviceoperatorv1.ServiceDependency_KIND_CLEANUP
		}
		spec.DependsOn = append(spec.DependsOn, &serviceoperatorv1.ServiceDependency{ServiceName: d.ServiceName, Kind: kind})
	}
	return spec
}
