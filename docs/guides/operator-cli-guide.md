# Using the Operator CLI

`minerva-operator` is a separate CLI/binary for **Platform Operators** (people who run a minerva
instance itself, not its tenants) — see [operator-cli-sdk-design.md](../design/operator-cli-sdk-design.md) for
why it's a distinct tool rather than a `minerva operator ...` subcommand (ADR-0017, ADR-0027). It
reuses the same authentication as `minerva` (no separate OAuth2 client) but talks to a different,
internal-only endpoint — see [CONTRIBUTING.md](../CONTRIBUTING.md) for how that endpoint is exposed
locally.

## Build

Requires Go 1.27+. From a checkout of this repository:

```sh
go build -o dist/minerva-operator ./cli-operator/cmd/minerva-operator
```

Or cross-compile release binaries (the same script also builds the tenant `minerva` CLI):

```sh
./scripts/build-cli.sh          # builds dist/minerva-operator-<os>-<arch> for linux/darwin/windows
./dist/minerva-operator-linux-amd64 version
```

## First steps

Point it at your instance's **internal** entrypoint (never the public Gateway `minerva` itself uses
— `requireOperator` can only identify a caller that arrives through it, ADR-0022/ADR-0027 Decision
3), then sign in as a User who is already a Platform Operator (the first one is whichever email
`IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL` names, design doc 10.4):

```sh
minerva-operator config profiles create default --url https://iam.your-minerva-instance.example
minerva-operator auth login
```

`--url` is IAM Admin's public URL, not the internal entrypoint: the profile's gateway address
(the internal entrypoint), OAuth2 client and login/token URLs come from `<url>/iam/device/config`
(`IAM_ADMIN_OPERATOR_GATEWAY_ENDPOINT`; see the CLI quickstart in the top-level README and ADR-0166).

Then run bootstrap/administration operations:

```sh
minerva-operator bootstrap seed-iam-permissions
minerva-operator service-accounts create --name=project-service
minerva-operator service-accounts create --name=audit-log-service
minerva-operator trusted-system-services register --service-account=<id> --service-group=<service>
minerva-operator operators grant --user=<user-id>
```

Login identity providers (generic OIDC or GitHub, [ADR-0120](../adr/0120-login-identity-providers-generalized-oidc-github-db-managed-envelope-encrypted-secrets.md))
are managed with `identity-providers`. The client secret is never taken as a flag value; pass a file
or `-` for stdin:

```sh
minerva-operator identity-providers create --id=corp --type=oidc --display-name="Corp SSO" \
  --issuer=https://idp.example.com --client-id=<id> --client-secret-file=./client-secret
printf '%s' "$SECRET" | minerva-operator identity-providers update --id=corp --client-secret-file=-
minerva-operator identity-providers list
minerva-operator identity-providers disable --id=corp
```

Providers seeded from `IAM_ADMIN_LOGIN_PROVIDERS` (`source=config`) can only be enabled or disabled;
the last enabled provider can be neither disabled nor deleted. The MCP adapter exposes only `list`,
`enable`/`disable` and `delete` (Operator listener); `create` and `update` stay CLI/Console-only so a
secret never passes through an LLM's context.

Every command supports the same `-o table|json|yaml`/`--verbose` flags as `minerva`. Saved profiles
and credentials live under `~/.config/minerva-operator/`, entirely separate from `minerva`'s own
`~/.config/minerva/` — the two CLIs never share state.
