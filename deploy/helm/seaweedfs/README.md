# deploy/helm/seaweedfs

SeaweedFS backend for the Storage Service ([ADR-0061](../../../docs/adr/0061-storage-service-self-hosted-seaweedfs.md)).

```sh
kubectl create namespace paas-storage
helm install seaweedfs deploy/helm/seaweedfs --namespace paas-storage --set allowedOrigin=https://console.minerva.example
```

Create the `seaweedfs-s3` Secret in `paas-storage` **before** the filer starts. It holds two files and is never committed:

- `s3.json` — the admin identity `storage-controller` uses to create buckets, enable versioning and purge:
  `{"identities":[{"name":"admin","credentials":[{"accessKey":"<ak>","secretKey":"<sk>"}],"actions":["Admin","Read","List","Tagging","Write"]}]}`
- `iam.json` — the STS role `storage-admin` assumes in `GetStorageCredentials` (ADR-0066). Same shape as the integration test in `services/storage/seaweedfs/sts_issuer_test.go`: role `TenantAccess`, an `sts:AssumeRole` trust policy, and an attached policy allowing `s3:*` (the per-request session policy does the narrowing). The trust policy's `Principal` must be the admin identity (`arn:aws:iam::000000000000:user/admin`, the identity named `admin` in `s3.json`), **never `"*"`**: the gateway that serves STS is published to browsers ([ADR-0101](../../../docs/adr/0101-web-console-browses-buckets-as-an-s3-client-with-per-access-credentials.md)), and with `"*"` a read-only session credential can call `AssumeRole` again, drop its session policy and reach every tenant's bucket (verified on SeaweedFS 4.48). `services/storage/seaweedfs`'s `TestSTSIssuer_SessionCredentialCannotReassumeTheRole` and `iam_example_test.go` guard this. `sts.signingKey` must be a **fixed**, randomly generated base64 key (e.g. `openssl rand -base64 32`) — if it changes, outstanding credentials stop validating. Set `sts.issuer` to `minerva-storage`. [`iam.example.json`](./iam.example.json) is that template (guarded by `iam_example_test.go`); copy it, replace the placeholder `signingKey`, and store it as `iam.json`.

The role ARN you choose, and the admin identity's keys, go in the Secret that the `StorageCell`'s `credentialsSecretRef` points at (ADR-0148, chart `deploy/helm/storage-cell`): `s3-access-key` / `s3-secret-key` (read by `storage-controller`) and `sts-access-key` / `sts-secret-key` / `sts-role-arn` (read by `storage-admin`). The endpoints (`http://seaweedfs-s3.paas-storage.svc:8333`) are the cell's `s3Endpoint` and `stsEndpoint` values; `stsEndpoint` follows `s3Endpoint` when empty. These replaced the former `STORAGE_CONTROLLER_S3_*` / `STORAGE_ADMIN_STS_*` environment variables.

`storage-admin` also creates the internal system buckets (`sys-<service>-<purpose>`, [ADR-0092](../../../docs/adr/0092-system-buckets-created-via-storage-platform-rpc-namespaced-by-caller.md)) through the S3 API with the same `sts-*` admin identity, so that identity needs `Admin` and `Write` (bucket creation, versioning). Without a cell's `stsEndpoint` (or `s3Endpoint`) the `StoragePlatformAdminService` RPCs answer `UNAVAILABLE`.

The Web Console, CLI and SDK all reach S3 through the public ingress ([ADR-0101](../../../docs/adr/0101-web-console-browses-buckets-as-an-s3-client-with-per-access-credentials.md)): `deploy/helm/traefik/dynamic/storage-s3-ingress-routers.yml` (replace its host together with `STORAGE_ADMIN_PUBLIC_S3_ENDPOINT`, which `GetStorageCredentials` returns to clients). The browser calls S3 cross-origin and SeaweedFS answers the CORS preflight itself, so the filer's `-s3.allowedOrigins` (default `*`) names the Web Console origin; set `allowedOrigin` per environment (`deploy/dev/cluster/storage.sh` uses `http://localhost:5173`). `deploy/helm/seaweedfs/chart_test.go` refuses a wildcard.

Topology is one replica each (smallest viable). Before relying on it for durability, add master peers and set replication.

With `filer.metadataStore.type=postgres` each filer Pod also runs HAProxy (the sidecar `metadata-proxy`), and the filer reaches Postgres through it on `127.0.0.1`. SeaweedFS 4.59 waits without a deadline on a Postgres whose node died, while holding a lock every bucket operation takes, and has no setting for it. HAProxy closes such a connection after 35 seconds, the same as the Platform's PgBouncer. It passes TLS through and holds no credentials. It looks `metadataStore.postgres.host` up for each connection, so a restored Postgres needs no filer restart. The host must be a name, not an IP address; a `*.svc` host is assumed to be in the cluster domain `cluster.local`.
