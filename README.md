<h1>
  <img src="docs/assets/readme-banner.svg" alt="minerva — Lightweight, portable, AI-native PaaS on Kubernetes" width="900">
</h1>

minerva is a Go + gRPC control plane for a lightweight, portable, AI-native, self-hosted cloud
platform on Kubernetes. See
[docs/architecture/control-plane-architecture.md](docs/architecture/control-plane-architecture.md) for the overall design,
[AGENTS.md](AGENTS.md) for contributor/agent guidance, and
[docs/CONTRIBUTING.md](docs/CONTRIBUTING.md) to build and run the full stack locally.

> **Status: pre-release.** minerva has not been released yet and there are no published binaries
> or Go module versions; build from a checkout of this repository.

## Design goals

- **Lightweight.** Start small and pay only for what runs: a minimal footprint, idle applications
  suspend to zero replicas, and metering and quotas keep usage visible and bounded. Multiple
  clusters can be added when you outgrow one.
- **Portable.** Kubernetes plus proven open-source components (Cilium, CloudNativePG, NATS,
  SeaweedFS, zot, Fluent Bit, VictoriaLogs) and standard protocols (OIDC, S3, OCI). There is no
  dependency on a specific cloud's managed services, so it runs on-premises or on any cloud.
- **AI-native.** Bring your own agent: it works through MCP, the CLI or the SDKs, runs code in
  isolated workspaces, and goes through the same authorization and audit trail as people. Built-in
  assistance drafts manifests and analyzes failed builds and releases, using your own LLM key.

### Measured footprint

Idle dev stack on a 2-node kind cluster (WSL2, 16 vCPU, 16 GB host), 2026-12-31, one replica per
service, no traffic:

| | Pods | Memory | CPU (cores) |
|---|---|---|---|
| minerva services (Go) | 37 | 1.6 GiB (43 MiB each on average) | 0.02 |
| Open-source components (Postgres, ClickHouse, SeaweedFS, NATS, Prometheus, ...) | 37 | 2.8 GiB | 0.14 |
| Kubernetes + Cilium | 13 | 2.4 GiB | 0.19 |

Each Application adds about 79 KB to etcd, and the smallest managed database plan idles at 53 MiB.
The dev stack also runs optional parts (Knative, Flagger, a dev DNS, an ACME test server)
that a minimal install does not need. These are single-host numbers, not production guarantees;
methods, sources and what has not been measured are in
[docs/architecture/footprint.md](docs/architecture/footprint.md).

## Building the CLI

Requires Go 1.27+:

```sh
git clone https://github.com/lon9/minerva.git && cd minerva
go build -o dist/minerva ./cli/cmd/minerva
./dist/minerva version
```

Or cross-compile release binaries for linux/darwin/windows:

```sh
./scripts/build-cli.sh          # builds dist/minerva-<os>-<arch>
./dist/minerva-linux-amd64 version
```

## Quickstart

`minerva` talks to one of your instance's control-plane deployments at a time, selected by a named
**profile** (similar to `kubectl` contexts or `gcloud` configurations). Point it at your instance:

```sh
minerva config profiles create default --url https://iam.your-minerva-instance.example
```

`--url` is your instance's public URL; the CLI reads the gateway address, OAuth2 client and login/token
URLs from `<url>/iam/device/config` and saves them in the profile. Sign-in is Hydra's OAuth 2.0 device
authorization grant, with IAM Admin's approval pages ([ADR-0166](docs/adr/0166-device-authorization-is-unified-on-hydra-native-rfc-8628-and-mcp-uses-it.md)).
Sign in interactively as a person:

```sh
minerva auth login
# To sign in, open https://hydra.your-minerva-instance.example/oauth2/device/verify?user_code=WDJBMJHT
# Waiting for you to complete sign-in...
```

Open the printed URL on any device with a browser (it doesn't need to be the machine running the
CLI — this also works over SSH or inside a container), confirm the code, sign in, choose Allow, and the
CLI finishes on its own:

```sh
# Logged in (profile "default").
```

From a script or CI job, use a ServiceAccount key instead (no browser required):

```sh
minerva auth login --service-account-key=./my-service-account-key.json
```

Once logged in, explore the IAM surface:

```sh
minerva iam whoami
minerva iam service-accounts create --project=<project-id> --name=deploy-bot
minerva iam role-bindings list --project=<project-id>
```

### Declare resources in a manifest

Instead of creating resources one command at a time, describe them in YAML and let `minerva` work
out the difference from what exists. Resources are matched by **name**, so there is no state file
and the same manifest can be applied to another Environment. See
[docs/examples/shop.yaml](docs/examples/shop.yaml) for an Environment, Application, Config, Topic
and Subscription. Its Config references a secret, so store that first:

```sh
minerva secrets create db-password
printf %s "$DB_PASSWORD" | minerva secrets versions add db-password --data-file -
minerva plan  -f docs/examples/shop.yaml     # show what would change; writes nothing
minerva apply -f docs/examples/shop.yaml
```

`apply` creates resources in dependency order, updates only the fields the manifest declares (so
changes made elsewhere are left alone), and waits for dependencies such as a Topic before its
Subscription. A change to an immutable field needs `--allow-replace`, and replacing a resource that
holds data asks you to retype its name. Secret values are never written in the file: a Config
references a secret by name and version (`secretRefs`), and `kind: Secret` declares only that the
secret exists. See [docs/design/cli-sdk-design.md](docs/design/cli-sdk-design.md) section 6.4
and [ADR-0130](docs/adr/0130-declarative-apply-with-names-field-mask-updates-and-etag.md).

Every command supports `-o table|json|yaml` for output format and `--verbose` to show the raw gRPC
status alongside friendly error messages. See [docs/design/cli-sdk-design.md](docs/design/cli-sdk-design.md) for
the full design (profiles, authentication, and the SDK the CLI is built on).

## Repository layout

- `services/<name>` - control-plane services (entrypoints in `cmd/`); see
  [docs/architecture/control-plane-architecture.md](docs/architecture/control-plane-architecture.md) for the full list
- `apis/paas/v1beta1` - CRD Go types (generated CRD YAML in `config/crd/bases`)
- `pkg`, `db` - libraries shared by the services, and database migrations and repositories
- `apps/agent-orchestrator` - an agent orchestrator: a user's Application that runs on the platform, not part of it
- `deploy` - Helm charts (`deploy/helm`), helmfile environments, Traefik routers, Kubernetes
  manifests and the kind dev cluster
- `proto/paas/**/*.proto` - the gRPC schema, generated via `buf generate`
- `sdk/go`, `sdk/typescript`, `sdk/python` - the Go, TypeScript and Python SDKs (the CLI is built
  on the Go one); cross-language behaviour is pinned by `sdk/testdata/`
- `cli`, `cli-operator` - the `minerva` (Tenant Users) and `minerva-operator` (Platform Operators) CLIs
- `web/console`, `web/operator-console` - the two Web Console SPAs; `web/packages` holds the code
  they share and `web/e2e` is the browser E2E suite
- `docs` - design docs, ADRs (`docs/adr/`), and phased implementation checklists

Building and running the full stack locally (Postgres/Valkey/Hydra, all services, bootstrap,
tests) is covered in [docs/CONTRIBUTING.md](docs/CONTRIBUTING.md), not here. Installing a
production instance is described in
[docs/guides/production-install.md](docs/guides/production-install.md) (Japanese); read the known
limitations in [.github/release-notes-header.md](.github/release-notes-header.md) first.

## Security

Report vulnerabilities privately, as described in [SECURITY.md](SECURITY.md).

## License

The control plane is licensed under the [GNU AGPL-3.0](LICENSE). The CLI, the Go, TypeScript and Python
SDKs, and the proto definitions are licensed under [Apache-2.0](sdk/go/LICENSE), so using them does not
put your own code under the AGPL. See [LICENSING.md](LICENSING.md) for the exact split and
[docs/CONTRIBUTING.md](docs/CONTRIBUTING.md#developer-certificate-of-origin-dco) for how to
contribute (DCO sign-off).
