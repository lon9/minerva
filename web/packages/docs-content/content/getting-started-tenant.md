# Getting started (Tenant)

This guide gets the `minerva` CLI installed and signed in, then takes you through your first
deployment: a Project, an Environment, an Application, a Build, a Release, and its public URL.

## 1. Install the CLI

Build from source (requires Go 1.27+), from a checkout of the repository:

```sh
go build -o dist/minerva ./cli/cmd/minerva
./dist/minerva version
```

Put `dist/minerva` on your `PATH`. To build binaries for linux, darwin and windows at once, run
`./scripts/build-cli.sh`.

## 2. Point it at your instance

`minerva` talks to one of your instance's control-plane deployments at a time, selected by a named
**profile** (similar to `kubectl` contexts or `gcloud` configurations):

```sh
minerva config profiles create default --url https://iam.your-minerva-instance.example
```

`--url` is your instance's public URL. The CLI reads the gateway address, the OAuth2 client and the
login and token URLs from it and saves them in the profile. Ask your Platform Operator for the URL if
you don't already have it.

## 3. Sign in

```sh
minerva auth login
# To sign in, open https://iam.your-minerva-instance.example/iam/device?user_code=WDJB-MJHT
# Waiting for you to complete sign-in...
```

Open the printed URL on any device with a browser (it does not need to be the same machine the CLI
is running on) and sign in. The CLI finishes on its own once you're done.

From a script or CI job, use a ServiceAccount key instead (no browser required):

```sh
minerva auth login --service-account-key=./my-service-account-key.json
```

Run `minerva iam whoami` to confirm you're signed in.

## 4. Deploy your first Application

The steps below create everything from scratch. Replace the placeholders in `<...>`.

### Create a Project and enable the services you need

Every resource lives in a Project. Creating one needs the Organization you belong to:

```sh
minerva projects create --name my-project --organization <organization-id>
minerva projects services enable application --project my-project --wait
minerva projects services enable build --project my-project --wait
minerva projects services enable release --project my-project --wait
```

Enabling is accepted at once and applied a few seconds later. Until `minerva projects services list` shows the service `ACTIVE`, its commands may be refused; `--wait` returns once it is. `minerva projects services available` lists everything you can enable.

### Create an Environment and set it as your default

```sh
minerva projects environments create --name dev --project my-project
minerva config profiles set-scope --project my-project --environment dev
```

From here on `--project` and `--environment` can be left out: the profile's defaults are used.

### Create the Application

```sh
minerva applications create --name hello --kind web --access-auth public
```

`--access-auth public` lets anyone open the URL in a browser. The default, `iam`, requires every
request to carry a Bearer token for a principal that holds `application.applications.invoke`.

### Build an image

Build from a Git repository:

```sh
minerva builds trigger --application hello \
  --git-url https://github.com/<owner>/<repo>.git --builder buildkit --wait
```

Or use an image that already exists:

```sh
minerva builds trigger --application hello --existing-image <registry>/<image>:<tag> --wait
```

What the platform enforces, and rejects only after you try:

- **Allowed registries.** `--existing-image` must come from a registry on the platform's allow
  list. The rejection message names the registry and lists the allowed ones; ask your Platform
  Operator to add another.
- **Non-root.** Containers run as a non-root user. An image whose user is root fails to start.
  Set a non-root `USER` in your Dockerfile. `minerva applications get` shows the reason
  `NonRootRequired` for such an Application.

`minerva builds list` shows the Build and its ID. For a private repository, register a Git
credential first (`minerva git-credentials --help`).

### Create the Release and promote it

Creating a Release does **not** deploy it: the Release stays *In progress* with the reason `AwaitingPromotion` until it is promoted. Pass
`--promote` to do both in one step:

```sh
minerva releases create --application hello --build <build-id> --port 8080 --promote --wait
```

Without `--promote`, run `minerva releases promote <release-id>` afterwards.

### Open the URL

```sh
minerva applications get hello
```

Open the Application's hostname in a browser, or call it with `curl`. A successful first
deployment answers `200`.

## Next steps

- Browse the **CLI reference** and **SDK reference** sections of this portal for everything else
  `minerva` and `sdk/go` can do.
- Prefer talking to an LLM host (Claude Code, Claude Desktop, GitHub Copilot, ...) instead of the
  CLI directly? See the **MCP reference** section - point your host at your instance's MCP Adapter
  URL and it handles sign-in itself.
