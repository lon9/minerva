# Getting started (Operator)

This guide gets the `minerva-operator` CLI installed and signed in. `minerva-operator` is a
separate CLI/binary for **Platform Operators** (people who run a minerva instance itself, not its
tenants) - it reuses the same authentication as `minerva` but talks to a different, internal-only
endpoint.

## 1. Install the CLI

Build from source (requires Go 1.24+):

```sh
go install github.com/lon9/minerva/cli-operator/cmd/minerva-operator@latest
```

## 2. Point it at your instance's internal entrypoint

Use the **internal** entrypoint, never the public Gateway `minerva` itself uses - only a caller
that arrives through it can be identified as an Operator:

```sh
minerva-operator config profiles create default --url https://iam.your-minerva-instance.example
```

`--url` is the instance's public URL. The internal entrypoint's address comes from the instance's
published settings (`IAM_ADMIN_OPERATOR_GATEWAY_ENDPOINT`); pass `--endpoint <host:port>` only if
it is not published.

## 3. Sign in

Sign in as a User who is already a Platform Operator (the first one is whichever email your
instance's `IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL` names):

```sh
minerva-operator auth login
```

Saved profiles and credentials live under `~/.config/minerva-operator/`, entirely separate from
`minerva`'s own `~/.config/minerva/` - the two CLIs never share state.

## Known limitations of the first release

Read these before you promise anything to your tenants.

- **No capacity figure.** The largest measurement put 2,000 Applications into etcd, on one machine and without
  their traffic. Raise limits in small steps and watch etcd and the controllers.
- **Losing the whole cluster loses tenant objects and images.** Only Platform state, tenant Database backups
  and audit archives are kept outside it. Tell your tenants (their guide says so too).
- **Backups survive the loss of a region only if you put them in another one.** Nothing checks where the
  bucket is.
- **One cluster of three k3s servers is the supported layout.** Additional workload clusters, dedicated
  storage or NATS clusters, and the clusters that `minerva-operator clusters create` makes are
  **experimental**: they work in our tests, and may change without a migration path.
- **A Database without high availability can stay down until its server is back.** It did when we stopped one. It
  started on another server only once the stopped one was removed from the cluster.
- **A server failure can lose the newest audit records.** They are accepted once one of the two ClickHouse servers
  has them; if that one loses its disk before the other copied them, they are gone.
- **Usage figures are not for billing.** An hour that could not be measured within about three hours stays missing, and
  closed hours are not corrected.
- **Container images are not published or signed.** You build them, scan them and push them to your own
  registry. Only the two CLIs are published.

## Next steps

- Run `minerva-operator operators whoami` to confirm you're signed in as an Operator.
- Browse the **CLI reference** section of this portal (both `minerva` and `minerva-operator` are
  shown here) for bootstrap and administration commands, e.g.
  `minerva-operator bootstrap seed-iam-permissions`, `minerva-operator trusted-system-services
  register`, `minerva-operator operators grant`.
- The **MCP reference** section documents every tool your instance's internal MCP Adapter listener
  exposes to Operators, including Operator-only tools not visible to Tenant Users.
