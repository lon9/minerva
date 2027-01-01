# Runbook: Storage Service

Part of the [Runbook](../RUNBOOK.md); the index there maps section names to files.

## Storage Service (storage-admin / storage-controller / SeaweedFS)

Design: [storage-service-design.md](../../design/storage-service-design.md). Chart: `deploy/helm/seaweedfs`
(namespace `paas-storage`, one replica each - no durability redundancy yet) and `deploy/helm/workload-rbac` (component `storage`) (storage-admin / storage-controller run in namespace `storage`).
Setup details for the credentials are in `deploy/helm/seaweedfs/README.md`.

- Create the `seaweedfs-s3` Secret (`s3.json`, `iam.json`) in `paas-storage` **before** the filer starts; it is
  never committed. The STS role ARN and the admin identity's keys go in the Secret the `StorageCell`'s
  `credentialsSecretRef` names (`s3-access-key`/`s3-secret-key`, `sts-access-key`/`sts-secret-key`/`sts-role-arn`;
  ADR-0066, ADR-0148).
- `storage-controller` is the only writer of `Bucket` CRDs' backing buckets (create, versioning on, purge). A
  deleted bucket is soft-deleted first and purged after the grace period (default 7 days, ADR-0065/0072).
- Internal services get their own `sys-<service>-<purpose>` buckets through `StoragePlatformAdminService.
  EnsureSystemBucket`/`GetSystemBucketCredentials` (ADR-0092); the namespace is the caller's service name.
- Storage down: bucket CRUD still works (it only touches the `Bucket` CRD) but new credentials cannot be issued.
  See "zot's S3 credentials" above for what the registry does meanwhile.

### Browsing objects from the Web Console (ADR-0101)

The Console, like the CLI and SDK, is an S3 client: `GetStorageCredentials` issues STS credentials (one access
per request: `read`, `write` or `delete`) and the browser talks to SeaweedFS directly. Four settings must agree
per environment, or the Console shows an error instead of the object list:

- `STORAGE_ADMIN_PUBLIC_S3_ENDPOINT` (storage-admin): the S3 URL handed back to clients, an http(s) origin with no
  path. Unset means the Console reports "no public S3 endpoint configured".
- The Traefik host in `deploy/helm/traefik/dynamic/storage-s3-ingress-routers.yml` (same host as above). It has no ForwardAuth
  on purpose (S3 requests are SigV4-signed); never move it into `routers.yml`.
- The Console origin in the filer's `-s3.allowedOrigins` (`deploy/helm/seaweedfs`). SeaweedFS defaults to
  `*`; a browser that sees `403` on the S3 preflight but works from the CLI means this origin is wrong.
- `config.cspConnectSrcExtra` in the web-console chart: the S3 origin, so the Console's CSP `connect-src` allows it.
  The CSP is enforced (`Content-Security-Policy`): a request to an origin that is not in `connect-src` is blocked by the
  browser and shows as `Refused to connect ... Content Security Policy` in the console. A bucket that lists fine from the
  CLI but fails in the Console with that message means the S3 origin is missing from `cspConnectSrcExtra`. A failure
  that says `blocked by CORS policy` is a different problem (the filer's `-s3.allowedOrigins`, or the S3 host not
  routed by Traefik).

**Before publishing the S3 gateway on an existing cluster**, check that the `TenantAccess` role's trust policy in
the `seaweedfs-s3` Secret's `iam.json` has `Principal: {"AWS": "arn:aws:iam::000000000000:user/admin"}`, not `"*"`
(`deploy/helm/seaweedfs/iam.example.json`), and restart the filer to load it. The gateway also serves STS, and with `"*"`
a read-only session credential can call `AssumeRole` again and write to every bucket (ADR-0101, decision 9).

Delete in the Console adds a delete marker (bucket versioning is always on), so an object can be recovered; the
Console has no permanent-delete or version list yet. Large uploads go through Traefik, which has not been tried
against a real cluster: if long uploads are cut off, raise the `web` entryPoint `respondingTimeouts`.
Local dev: `make dev-cluster-up` re-applies SeaweedFS with the Vite origin allowed and writes
`STORAGE_ADMIN_PUBLIC_S3_ENDPOINT=http://s3.localtest.me:8000` to `.env`; restart `make dev FEATURES=application` to pick it up.
