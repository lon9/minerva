# Workload cluster values (production template)

Per-cluster overrides for the releases that run in a workload cluster and call the
Platform. Copy this directory per cluster, replace `minerva.example` with the real
base domain, and pass each file with `-f` after the chart's own values.

Public names (all resolve to the Platform's Traefik; see
`docs/todo/multi-cluster-helm-implementation-todo.md`, Phase 4):

| Name | Entry point | What it serves |
|---|---|---|
| `hydra.minerva.example` | workload (8002) | `/oauth2/token` only (controllers' client_credentials) |
| `workload.minerva.example` | workload (8002) | Platform RPCs (storage, notification ingest, application platform); no Host rule, any name reaching the entry point works |
| `s3.minerva.example` | workload (8002) | Storage S3 |
| `iam-authz.minerva.example` | workload (8002) | mTLS gRPC for iam-nodeagent |
| `registry.minerva.example` | web | zot pull/push and the Bearer `/token` realm |
| `nats.minerva.example` | tenantnats (4222) | Tenant NATS, TLS passthrough |

JWKS (`/.well-known/jwks.json`) has no Host rule, so `workload-auth` reads it from
`hydra.minerva.example` too.

TLS: Traefik terminates it on the workload entry point itself (`traefik.ports.workload.http.tls`),
so the load balancer in front must be L4 (TCP passthrough). The iam-authz and OTLP routes verify client
certificates in Traefik, which a terminating load balancer would make impossible. The server
certificate in the `minerva-workload-mtls` Secret must list every name above that uses the workload
entry point (`workload`, `hydra`, `s3`, `iam-authz`, `otlp`, all under the base domain), and the
clients must trust its CA. Hydra sees `X-Forwarded-Proto: https` from Traefik.
