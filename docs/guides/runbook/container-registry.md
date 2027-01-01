# Runbook: Container Registry (zot + registry-admin)

Part of the [Runbook](../RUNBOOK.md); the index there maps section names to files.

## Container Registry (zot + registry-admin)

Design: [container-registry-design.md](../../design/container-registry-design.md). The deploy chart is
`deploy/helm/zot` (install with `--namespace registry`). The former raw manifest was applied to the local kind cluster only (2026-10-02, ADR-0093
"実装版の結合確認"); the chart itself is not deployed yet. The procedures below are derived from the code and the Phase 0 findings, not
from an observed rotation.

### zot's S3 credentials (registry-s3-credentials sidecar)

zot holds no S3 key and there is **no `zot-s3` Secret** (ADR-0093). The `registry-s3-credentials`
native sidecar in the zot Pod fetches short-lived STS credentials for `sys-registry-blobs` from
Storage Service (`GetSystemBucketCredentials`) and serves them to zot on `127.0.0.1:8080`. It
authenticates to Storage with the same Hydra client as registry-admin (`service_name=registry`).

Requirements and setup:

- Kubernetes 1.29 or newer (native sidecar: `initContainers` + `restartPolicy: Always`). The kind dev
  cluster is `kindest/node:v1.37.0` (`deploy/dev/cluster/versions.env`), so it qualifies.
- Create `Secret registry-hydra-client` (`client-id`, `client-secret`) in the Namespace that runs zot.
  It is a copy of registry-admin's Hydra client: the system bucket Namespace follows the verified
  `service_name`, so the sidecar must present the same identity.
- Build and load the image: `make image-registry-s3-credentials`, then
  `kind load docker-image <image> --name minerva-dev` (dev).
- `STORAGE_PLATFORM_ADMIN_ADDR` is `host:port` only. A URL is refused at startup.

Behaviour to expect:

- Storage down: the sidecar keeps serving the credentials it holds until they expire, so pull and
  push continue. If the Pod is recreated while Storage is down, the sidecar's startup probe fails
  (`503`) and the Pod stays `Init:0/1`; it starts by itself about a minute after Storage returns.
- Credentials are refreshed 10 minutes before expiry (lifetime 1 hour).
- Storage down **past the credentials' expiry** (observed 2026-10-02): the sidecar answers `503` and
  zot cannot reach S3. zot then answers blob reads with **`404`, not a 5xx** (`failed to stat blob`
  in its log), so a `404` on a blob that should exist during a Storage outage means this, not a
  missing image. An upload that is in flight when the credentials expire fails with `500`
  (`upload part: NoCredentialProviders`) and must be restarted. After Storage returns, zot recovers
  on its own in about 20 seconds; no Pod restart is needed.

**Rotating the Hydra client secret.** Two Pods use the client: registry-admin and the zot Pod's
sidecar. Update both Secrets (`registry-hydra-client` in the zot Namespace and registry-admin's own)
in the same change, then restart both Deployments. A sidecar left on the old secret cannot refresh
its S3 credentials, so it serves the cached ones until they expire (up to an hour) and then answers
`503` (not observed on a real cluster; derived from the credential cache's behaviour).

**Dev environments without STS.** If Storage cannot issue STS credentials (no STS-capable backend),
fall back to a static key (ADR-0093 Alternative 1): create `Secret zot-s3` (`accesskey`, `secretkey`),
remove the sidecar and `AWS_CONTAINER_CREDENTIALS_FULL_URI` from the zot Deployment, and set
`accesskey`/`secretkey` in `storageDriver` of `zot-config` (zot's config has no Secret reference,
so template them in from the Secret at deploy time). The static key never
renews, so rotate it by hand. Do not use this in production.

### Local dev (`make dev FEATURES=application`)

To run the Audit Log Service and the execution platform together, run `make dev-up FEATURES=audit` and
`make dev-cluster-up` once, then `make dev FEATURES="audit application"` (`make dev` plus `audit-writer`/`audit-admin` and everything
`make dev FEATURES=application` adds). `make dev-bootstrap` also gives organization-admin its own trusted ServiceAccount
(`organization`, no operator endpoint) and enables its audit/notification recording in `.env`.

`make dev-bootstrap` runs `deploy/dev/cluster/zot.sh` (host-run stack only; the Kind Helm stack installs the `zot` chart instead, and the two must not share a cluster): it generates the token signing key
(state dir, `registry-token-key.pem`), creates the `sys-registry-blobs` bucket in SeaweedFS, applies
`deploy/dev/cluster/zot.yaml` (static admin S3 key, no credential sidecar; namespace `registry`, the one
`deploy/helm/seaweedfs`'s NetworkPolicy allows) and writes `REGISTRY_ADMIN_*` / `BUILD_CONTROLLER_REGISTRY_*` to
`.env`. `make dev FEATURES=application` then runs registry-admin and `zot-forward` (`localhost:5050`). Build pushes use
zot's ClusterIP as the registry host, so rerun `zot.sh` if the Service is recreated.

Deployed Applications and Functions are served by the in-cluster Traefik's `apps` entryPoint, which is
ClusterIP only. `make dev FEATURES=application` also runs `apps-forward` (`localhost:9443`), so open
`https://<hostname>.apps.localtest.me:9443/` (self-signed certificate; `-k` for curl). Functions in the
default `IAM` mode need a Bearer token.
Then run `make dev-bootstrap` once registry-admin is up: it registers `registry` in IAM and pulls its
catalog, which creates the `registry.repositories.publisher` / `tagCleaner` roles that Build's
`OnProjectServiceEnabled` self-grants (without them enabling `build` fails).
Not covered: kubelet pulls of Application images from zot.

### Rotating the token signing key

registry-admin signs every registry token with one ECDSA P-256 key, and zot verifies it with the
matching certificate (`Secret zot-token-cert`, key `tls.crt`, mounted at `http.auth.bearer.cert`).
Both sides hold exactly one key: registry-admin reads `REGISTRY_ADMIN_SIGNING_KEY_PATH` once at
startup, tokens carry no `kid`, and zot's `cert` takes a single certificate, so **there is no
overlap period** - a token signed with the old key is refused by zot as soon as zot loads the new
certificate. Whether zot re-reads `cert` without a restart is unverified; assume it does not.

1. Generate the new key and certificate (`openssl ecparam -name prime256v1 -genkey -noout`, then a
   self-signed certificate over it). Keep the old pair until step 5.
2. Update both Secrets in the same change: registry-admin's signing-key Secret and
   `zot-token-cert`.
3. Restart zot and registry-admin back to back (order does not matter; the window below is the
   same either way).
4. Expect a window of up to a minute, plus the token TTL (default 5 minutes,
   `REGISTRY_ADMIN_TOKEN_TTL`) for tokens already handed out: `docker push`/`pull` that holds an old
   token gets `401`. `docker` fetches a fresh token and retries, but a long push can fail once and
   must be restarted. Rotate outside business hours.
5. Check `docker login` + `docker pull` against `registry.<domain>` and
   `minerva repositories list`, then destroy the old private key.

A suspected key leak is the same procedure with no waiting: the key can mint a token for any
repository, so rotate first and review the `registry.token.*` audit events afterwards.

### Handing the kubelet its pull credential

Pods in tenant Namespaces pull from `registry.<domain>` with **no** imagePullSecret and no static
node credential (ADR-0132, replacing ADR-0073 8節). The kubelet's credential provider
(KEP-4412, Kubernetes v1.34+; binary `cmd/registry-credential-provider`) hands the Pod's own
ServiceAccount token (audience = iam-admin's `workloadIdentity.pullAudience`) to containerd as the
Basic password of the user `project-agent-token`. registry-admin's `/token` has iam-admin's
`ResolveProjectAgent` verify it against the cluster's issuer, derive the Project from the Namespace
(`env-<environment_id>`) and authorize `project-agent:<project_id>` with `CheckPermission` on
`registry.repositories.read`. A leaked node therefore exposes only the images of Projects whose Pods
run on it, and nothing needs rotating.

Setup:

1. iam-admin: set `workloadIdentity.pullAudience` (must differ from the exchange audience).
2. registry-admin: set `iam.platformAdminAddr` (iam-admin's platform listener) and give it its Hydra
   client; `ResolveProjectAgent` is callable by trusted system services only.
3. Every node: install the provider binary, a `CredentialProviderConfig` whose `matchImages` cover the
   registry host and `tokenAttributes.serviceAccountTokenAudience` = the pull audience, and grant the
   node group the `serviceaccounts/token` audience permission (`minerva:node-pull-token-audience`).
   `deploy/dev/cluster/credential-provider.sh` is the dev reference; production does this in node
   provisioning.
4. Each Project gets the read-only `registry.repositories.puller` role for its own agent when Registry
   is enabled for it. Sharing an image with another Project means that owner grants the role to the
   other Project's agent.

### Pull-through cache on a workload cluster (ADR-0151)

Each workload cluster runs a cache zot (`deploy/helm/registry-cache`) that nodes' containerd tries
first through `hosts.toml`; the Pod's image reference and the per-Pod bearer token are unchanged, so
a token for another Project is still rejected by the cache (401). The cache fetches from the Platform
zot with its own account, `registry-cache-sync-<cluster id>` (a normal ServiceAccount in the
`registry-controllers` service group, which holds `puller` on every Project with Registry enabled).

**Installing.** `clusters join` (step `cache-sync`) creates the account and writes
`registry-cache/registry-cache-sync-credentials` (key `sync-credentials.json`, keyed by the upstream
host **without scheme and with the port**, otherwise zot syncs anonymously and gets 401). Then install
the chart with `upstream.host`, `token.realm` / `token.service` (equal to registry-admin's), a copy of
the Platform's `zot-token-cert` Secret in the same namespace, and `networkPolicy.enabled=true`
(needs Cilium; with it, `networkPolicy.upstreamPorts` must include the port of the token realm if
that is not 443). A Project that enabled Registry before the group grant existed has no `puller` for
the group: disable and re-enable Registry for it.

**Node mirror.** k3s nodes get `certs.d/registry.<domain>/hosts.toml` from `clusters join`, pointing at
`http://127.0.0.1:<service.nodePort>` (default 30501). For a cluster whose distribution is `existing`
(join does not touch nodes) place the same file on every node by hand:

```toml
server = "https://registry.<domain>"
[host."http://127.0.0.1:30501"]
  capabilities = ["pull", "resolve"]
```

If the cache is down, containerd falls through to `server` (immediately on connection refused, after
~90 s if it hangs), so a cache outage costs bandwidth, not availability.

**Capacity.** zot has no size-based eviction. When the PVC is full, sync fails (`no space left on
device`), clients get 404 from the cache, and containerd continues to the Platform zot, so pulls still
succeed but every one goes upstream, and each failed sync still downloads layers from the upstream first.
Watch `kubelet_volume_stats_used_bytes / kubelet_volume_stats_capacity_bytes` of
`registry-cache-data` and grow the claim at 70%, alert at 85% (the StorageClass must allow
expansion). Size it as the total size of the distinct images pulled by the cluster; only one copy of
each is stored, however many nodes pull it. If it is already full and growing is not possible, delete
the PVC and the Pod: the cache refills from the upstream on demand (that costs upstream bandwidth once).

**Rotating the sync credential.** `minerva-operator service-accounts rotate-secret` for
`registry-cache-sync-<cluster id>`, update the Secret `registry-cache-sync-credentials`, and
restart the cache Deployment (zot reads the file at start). Rotating the Platform's token signing
key means updating the copy of `zot-token-cert` in every workload cluster at the same time (see
"Rotating the token signing key"), then restarting the caches.

**Revoking a cluster.** `clusters remove` takes the account out of the service group, after which
the upstream refuses new syncs with that credential. How long a token or authorization decision the
cache already holds keeps working has not been measured on a cluster yet (implementation TODO,
Phase 2); until it is, treat revocation as effective after the token lifetime (300 s) plus the
authz cache TTL. Images already in the cache stay readable to holders of a valid Project token.

**Adding a permission to `registry-controllers`.** The group is what the cache account's reach is
made of: any role granted to it is usable by every workload cluster's cache credential, directly
against the upstream. Review such a grant like a credential grant.
