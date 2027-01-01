package join

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The pull-through cache of a workload cluster pulls images from the Platform's
// registry with an ordinary ServiceAccount of its own (ADR-0151). The account is
// not a trusted system service: it joins the registry's service group, so it
// reads exactly the Projects that enabled Registry, and removing the cluster
// takes it out of the group.
const (
	// registryService names the service group of the registry (registry-controllers).
	registryService = "registry"

	cacheSyncPrefix = "registry-cache-sync"
	// The Secret is the only place the credentials live. The cache's chart
	// mounts it as its sync credentialsFile and does not own it.
	cacheNamespace      = "registry-cache"
	cacheSyncSecretName = "registry-cache-sync-credentials"
	cacheSyncSecretKey  = "sync-credentials.json"
)

func cacheSyncAccountName(clusterID string) string { return cacheSyncPrefix + "-" + clusterID }

type syncCredential struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// upstreamKey is the key of the credentials file: the upstream's host, with no
// scheme. The cache's configuration names the upstream by a URL without a port,
// so that zot looks the credentials up by this host alone.
func (r *run) upstreamKey() string { return "registry." + r.cfg.Platform.Domain }

// cacheSync creates the cluster's cache sync account, puts it in the registry's
// group and stores its credentials in the cluster. Joining a group gives
// authority, so only a human Operator may (ADR-0147); another caller passes
// only where the credentials are already in place.
func (r *run) cacheSync(ctx context.Context) (string, error) {
	iam, closer, err := r.deps.IAM(ctx)
	if err != nil {
		return "", fmt.Errorf("connect to IAM Admin: %w", err)
	}
	defer r.close(closer)

	caller, err := iam.WhoAmI(ctx)
	switch {
	case status.Code(err) == codes.PermissionDenied || (err == nil && !caller.GetIsOperator()):
		return r.cacheSyncInPlace(ctx)
	case err != nil:
		return "", fmt.Errorf("ask IAM Admin who the caller is: %w", err)
	}

	name := cacheSyncAccountName(r.cfg.ID)
	created, err := iam.CreateInternalServiceAccount(ctx, name)
	if err != nil {
		return "", fmt.Errorf("%s: create the ServiceAccount: %w", name, err)
	}
	id, clientID := created.GetServiceAccount().GetServiceAccountId(), created.GetHydraClientId()
	if id == "" || clientID == "" {
		return "", errors.New("IAM Admin returned no ServiceAccount id or Hydra client id")
	}
	held, err := r.cacheCredential()
	if err != nil {
		return "", err
	}
	// A secret is shown once and rotating it cuts the running cache off, so it is
	// rotated only when the cluster holds none of this client's.
	if held.Username != clientID || held.Password == "" {
		secret := created.GetClientSecret()
		if secret == "" {
			r.logf("%s: no secret of this client can be recovered; rotating it", name)
			rotated, err := iam.RotateServiceAccountSecret(ctx, id)
			if err != nil {
				return "", fmt.Errorf("%s: rotate the client secret: %w", name, err)
			}
			clientID, secret = rotated.GetHydraClientId(), rotated.GetClientSecret()
		}
		if clientID == "" || secret == "" {
			return "", errors.New("IAM Admin returned no client secret")
		}
		if err := r.storeCacheCredential(ctx, syncCredential{Username: clientID, Password: secret}); err != nil {
			return "", err
		}
	}
	// On every run: a run may have stopped between the Secret and this.
	if err := iam.JoinServiceGroup(ctx, id, registryService); err != nil {
		return "", fmt.Errorf("%s: join the %s service group: %w", name, registryService, err)
	}
	return fmt.Sprintf("%s pulls as a member of the %s group", name, registryService), nil
}

// cacheSyncInPlace passes for a caller that cannot join groups when the cluster
// holds the credentials; the membership itself cannot be read without a human
// Operator.
func (r *run) cacheSyncInPlace(ctx context.Context) (string, error) {
	held, err := r.cacheCredential()
	if err != nil {
		return "", err
	}
	if held.Username == "" || held.Password == "" {
		return "", fmt.Errorf("a human Operator must create %s and add it to the %s group: joining gives authority. "+
			"Run join as one, after which this caller can run it again", cacheSyncAccountName(r.cfg.ID), registryService)
	}
	return "the credentials are in place; the membership was not re-checked, which needs a human Operator", nil
}

// cacheCredential is the credential the cluster holds for the upstream, empty
// while there is none.
func (r *run) cacheCredential() (syncCredential, error) {
	// A Secret that is missing is "". The error of a parse could quote the secret.
	raw, err := r.clientSecretValue(context.Background(), cacheNamespace, cacheSyncSecretName, cacheSyncSecretKey)
	if err != nil || raw == "" {
		return syncCredential{}, err
	}
	var held map[string]syncCredential
	if err := json.Unmarshal([]byte(raw), &held); err != nil {
		return syncCredential{}, fmt.Errorf("secret %s/%s is not a credentials file", cacheNamespace, cacheSyncSecretName)
	}
	return held[r.upstreamKey()], nil
}

func (r *run) storeCacheCredential(ctx context.Context, credential syncCredential) error {
	file, err := json.Marshal(map[string]syncCredential{r.upstreamKey(): credential})
	if err != nil {
		return fmt.Errorf("encode the credentials file: %w", err)
	}
	// The cache's chart may not be installed yet, so its Namespace is made here.
	if err := apply(ctx, r.target, fieldManager, namespaceObject(cacheNamespace)); err != nil {
		return err
	}
	return apply(ctx, r.target, fieldManager, secretObject(cacheNamespace, cacheSyncSecretName, map[string]string{cacheSyncSecretKey: string(file)}))
}
