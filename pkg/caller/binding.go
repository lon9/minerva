package caller

import (
	"context"
	"fmt"
	"sort"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// AnyService, as the allowed identity of a Trusted procedure, admits every
// trusted system service. It is for RPCs whose handler already confines the
// caller to its own resources (for example a grant that always lands on the
// caller's own service group).
const AnyService = "*"

// PlatformAutomation is the service group of the service accounts that drive
// platform operations from CI/CD or batch jobs through the Operator SDK
// (ADR-0125). A policy lists it, beside the services that really call an RPC,
// on the RPCs ADR-0125 opened to automation; an Operator registers such an
// account with this group. No product service uses it.
const PlatformAutomation = "platform-automation"

// ClusterAutomation is the service group of the account that joins and
// verifies workload clusters from CI (ADR-0147). It is not PlatformAutomation:
// among the policies that name services, only the few cluster RPCs list it.
// That does not bound everything its credential can do: it still has what every
// trusted service has (AnyService procedures, and the audit and notification
// ingest, which no ServiceBindingPolicy guards). Registering trusted services
// stays with a human Operator.
const ClusterAutomation = "cluster-automation"

// WithAutomation returns the services that call an RPC plus PlatformAutomation,
// for an RPC the Operator SDK also exposes (ADR-0125).
func WithAutomation(services ...string) []string {
	return append(append([]string(nil), services...), PlatformAutomation)
}

// Procedures lists every RPC of the given services as Connect procedure paths
// ("/pkg.v1.Service/Method"), from the generated descriptors, for
// ServiceBindingPolicy.Validate: an RPC added to a proto but not to the policy
// then fails the owning package's test.
func Procedures(services ...protoreflect.ServiceDescriptor) []string {
	var out []string
	for _, svc := range services {
		methods := svc.Methods()
		for i := 0; i < methods.Len(); i++ {
			out = append(out, "/"+string(svc.FullName())+"/"+string(methods.Get(i).Name()))
		}
	}
	return out
}

// ServiceBindingPolicy binds each RPC of one service to the trusted system
// services that may call it (ADR-0125). Every RPC must be classified, so a
// new RPC cannot be added without deciding who may call it: an RPC missing
// from the policy is denied to every trusted service, and Validate fails the
// owning package's test.
//
// The policy narrows only trusted system services. A Platform Operator, a
// plain user and an untrusted service account all reach the handler, which
// keeps its own check (RequireOperator and the like): the policy is an extra
// door in front of the handler, not a replacement for its guard.
type ServiceBindingPolicy struct {
	// Trusted maps a procedure ("/pkg.v1.Service/Method") to the identities
	// of the trusted services allowed to call it; see Caller.ServiceIdentity.
	Trusted map[string][]string
	// OperatorOnly lists the procedures no trusted service may call.
	OperatorOnly []string
}

// ServiceIdentity is the name a trusted service is bound by: its verified
// service group (per-cluster accounts of one service share it), or its
// service name when it has no group. It is "" for a caller that is not a
// trusted service, and for a trusted service with neither.
func (c Caller) ServiceIdentity() string {
	if !c.IsTrustedSystemService {
		return ""
	}
	if c.ServiceGroup != "" {
		return c.ServiceGroup
	}
	return c.ServiceName
}

// Admit decides whether the caller described by h may reach procedure.
// A request without a recognizable principal is unauthenticated.
func (p ServiceBindingPolicy) Admit(procedure string, h Headers) error {
	c, err := FromHeaders(h)
	if err != nil {
		return err
	}
	return p.AdmitCaller(procedure, c)
}

// AdmitCaller is Admit for a caller already authenticated, by a service that
// verifies the bearer token itself instead of reading ForwardAuth's headers.
func (p ServiceBindingPolicy) AdmitCaller(procedure string, c Caller) error {
	if !c.IsTrustedSystemService {
		return nil
	}
	identity := c.ServiceIdentity()
	if identity == "" {
		return connect.NewError(connect.CodePermissionDenied, "caller: trusted service has neither a service group nor a service name")
	}
	for _, allowed := range p.Trusted[procedure] {
		if allowed == AnyService || allowed == identity {
			return nil
		}
	}
	return connect.Errorf(connect.CodePermissionDenied, "caller: service %q may not call %s", identity, procedure)
}

// Validate checks the policy against every procedure of the service it
// guards: each is classified exactly once, every entry names a real
// procedure, and each Trusted procedure allows at least one service.
func (p ServiceBindingPolicy) Validate(procedures []string) error {
	known := make(map[string]bool, len(procedures))
	for _, proc := range procedures {
		known[proc] = true
	}
	operatorOnly := make(map[string]bool, len(p.OperatorOnly))
	for _, proc := range p.OperatorOnly {
		operatorOnly[proc] = true
	}

	var problems []string
	for _, proc := range sortedKeys(p.Trusted) {
		switch {
		case !known[proc]:
			problems = append(problems, proc+": not a procedure of the service")
		case operatorOnly[proc]:
			problems = append(problems, proc+": both Trusted and OperatorOnly")
		case len(p.Trusted[proc]) == 0:
			problems = append(problems, proc+": Trusted with no allowed service (list it as OperatorOnly)")
		}
	}
	for _, proc := range p.OperatorOnly {
		if !known[proc] {
			problems = append(problems, proc+": not a procedure of the service")
		}
	}
	for _, proc := range procedures {
		if _, trusted := p.Trusted[proc]; !trusted && !operatorOnly[proc] {
			problems = append(problems, proc+": not classified")
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("caller: service binding policy: %v", problems)
	}
	return nil
}

func sortedKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ServiceBindingInterceptor enforces policy in front of a handler. A connect
// v2 server interceptor wraps every RPC type, so a streaming RPC cannot bypass
// it. It runs before the request is decoded and reads the caller from the
// call's headers.
func ServiceBindingInterceptor(policy ServiceBindingPolicy) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			info, ok := connect.CallInfoForServerContext(ctx)
			if !ok {
				return connect.NewError(connect.CodeUnauthenticated, "caller: no call information in the context")
			}
			if err := policy.Admit(spec.Procedure, info.RequestHeader()); err != nil {
				return err
			}
			return next(ctx, spec, stream)
		}
	}
}
