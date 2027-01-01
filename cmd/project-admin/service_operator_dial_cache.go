package main

import (
	"sync"

	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
)

// serviceOperatorDialCache memoizes a ServiceOperatorDialer by endpoint so
// EnableService (low frequency) and CreateProject (once per call, via
// NotificationServiceEnabler) share one dialed client per target service
// instead of dialing (and leaking) a new gRPC connection on every call - the
// same gap dialIAMPlatformAdmin/dialOrganizationPlatformAdmin never had,
// since those dial once at startup (see
// the loadtest-authz-checkpermission record (git history)'s follow-up candidates).
// The lock is held across the dial itself, mirroring
// services/iam/authz.Service.loadCatalog's TTL cache: concurrent callers
// racing in for the same not-yet-cached endpoint coalesce into one dial
// instead of each dialing independently.
type serviceOperatorDialCache struct {
	mu      sync.Mutex
	clients map[string]serviceoperatorv1.ServiceOperatorServiceClient
	dial    func(endpoint string) (serviceoperatorv1.ServiceOperatorServiceClient, error)
}

func newServiceOperatorDialCache(dial func(endpoint string) (serviceoperatorv1.ServiceOperatorServiceClient, error)) *serviceOperatorDialCache {
	return &serviceOperatorDialCache{
		clients: make(map[string]serviceoperatorv1.ServiceOperatorServiceClient),
		dial:    dial,
	}
}

// dialCached returns the cached client for endpoint, dialing and caching one
// on first use. A failed dial is never cached, so the next call retries it -
// a transient failure (e.g. the target not registered yet) does not
// permanently strand callers of this endpoint.
func (c *serviceOperatorDialCache) dialCached(endpoint string) (serviceoperatorv1.ServiceOperatorServiceClient, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if client, ok := c.clients[endpoint]; ok {
		return client, nil
	}
	client, err := c.dial(endpoint)
	if err != nil {
		return nil, err
	}
	c.clients[endpoint] = client
	return client, nil
}
