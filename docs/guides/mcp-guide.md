# Using minerva via MCP

The MCP Adapter (`cmd/mcp-adapter`) exposes the Control Plane's RPCs as MCP tools over Streamable
HTTP, so an MCP host (Claude Code, Claude Desktop, GitHub Copilot, ...) can call them directly. It is
its own OAuth 2.1 Resource Server (design: [mcp-adapter-design.md](../design/mcp-adapter-design.md),
[ADR-0034](../adr/0034-mcp-adapter-streamable-http-oauth-resource-server.md)): the host discovers
sign-in through the standard MCP flow (401 + `WWW-Authenticate` -> RFC 9728 Protected Resource
Metadata -> Authorization Code + PKCE against Hydra).

A host needs the URL only. It registers its own OAuth client with your instance the first time it
connects ([ADR-0165](../adr/0165-agents-register-their-own-oauth-clients-through-a-minerva-registration-endpoint.md)):
there is no client ID to configure. The consent page marks the client as unverified, because its
name is chosen by the program itself, and shows where your browser will return to.

- The redirect URI must be loopback `http` (any port) or a custom scheme. An `https` one is
  accepted only for a host the operator lists in `clients.mcp.registrationRedirectHosts` (by default
  `vscode.dev` and `insiders.vscode.dev`, which VS Code needs in a remote window). An `https` URI on
  another host is left out of the registration; any other URI that is not allowed refuses it.
- You can have up to 20 clients. One that is never consented to is removed after 24 hours, and one
  unused for 30 days is removed too; the host then has to register again.

To see or remove your clients, use `minerva iam mcp-clients list` / `delete CLIENT_ID`, or "MCP
clients" in the Web Console's account menu.

**Removing a client is how you stop an agent**
([ADR-0169](../adr/0169-removing-an-mcp-client-stops-the-agent.md)). Within a few seconds every call
it makes is refused (a Function's public URL within about 40 seconds), and it cannot sign in again
with that client. The Tasks it created are closed, which **deletes what they own**, including
databases and key-value stores; this cannot be undone. Things it made outside a Task stay until you
delete them (a workspace until it expires). This does not apply to an agent that runs as a
ServiceAccount: remove its roles or delete it, and allow up to 10 minutes.

To see what an agent is working on, open a Task in the Web Console (Tasks, then its purpose): it
lists what the Task owns with each resource's state, its child Tasks and the client that created it.
"Stop agent" on that page removes the client, and is offered only for Tasks you created through one
of your own clients.

## What a host is allowed to do

Signing in from an MCP host shows a consent page where you choose what the host may do
([ADR-0034](../adr/0034-mcp-adapter-streamable-http-oauth-resource-server.md)):

- **Read only** (the default): tools that only read. Other tools are not listed.
- **Read and change**: every tool, including deletes (which still ask for confirmation).

Either way it acts as you, within your own permissions. The token is for MCP only: it cannot call
anything that is not an MCP tool, even if sent to the API directly, and the MCP Adapter refuses the
tokens of the CLI and the Console. To change the choice, sign in again.

An MCP client can never issue or rotate a ServiceAccount's client secret, because the secret would keep
working after you remove the client. It can create a ServiceAccount without credentials (for Workload
Identity); create the others with the CLI or the Console. For the same reason it cannot rotate an
Application's webhook secret.

Nor can it give anyone access: creating a role binding, changing a custom role, adding a group or
Organization member, approving an access request and creating a Workload Identity binding are not MCP
tools. Do them yourself with the CLI or the Console. Removing access stays available.

**Unattended runs** (no person to sign in) use a ServiceAccount instead. Create one with a client secret
and give it roles as usual: its permissions come from those roles only, and there is no consent page.
Get a token with the `client_credentials` grant, naming the MCP audience and both scopes
(`audience=minerva-mcp`, `scope=mcp:read mcp:write`; the Adapter needs `mcp:read` on every request),
and send it as the bearer token. A ServiceAccount that should only read gets a read-only role.
Tokens expire, so request a new one when needed. Deleting needs the delete permission, since nobody
can answer a confirmation; temporary work is cleaned up by the Task's deadline.

It runs two listeners ([ADR-0036](../adr/0036-mcp-adapter-tenant-operator-audience-split.md)),
mirroring the same Tenant/Operator split `cmd/iam-admin` uses for its own APIs
([ADR-0022](../adr/0022-iam-platform-admin-network-boundary.md)):

- **Tenant listener** (public, e.g. `https://mcp.your-minerva-instance.example`): Tenant RPC tools
  only. Give this URL to a regular Tenant User's MCP host.
- **Operator listener** (internal-only, reachable only inside your network/VPN, e.g.
  `https://mcp-operator.your-minerva-instance.example`): Tenant tools **and** Operator-only tools
  (`iam_platform_admin_*`). Give this URL only to a Platform Operator's MCP host.

## Host configuration

Claude Code (`claude mcp add`):

```sh
claude mcp add --transport http minerva https://mcp.your-minerva-instance.example
```

The other entries below only show where the URL goes. We have not checked sign-in with them.

Claude Desktop (`claude_desktop_config.json`):

```json
{
  "mcpServers": {
    "minerva": {
      "url": "https://mcp.your-minerva-instance.example"
    }
  }
}
```

GitHub Copilot (VS Code, workspace `.vscode/mcp.json` — or use the Command Palette's "MCP: Add
Server" to generate this interactively, or add the same entry under `mcp.servers` in User Settings
to make it available across workspaces):

```json
{
  "servers": {
    "minerva": {
      "type": "http",
      "url": "https://mcp.your-minerva-instance.example"
    }
  }
}
```

## Signing in without a browser

Signing in as a person needs a browser: the authorization server's registration endpoint registers MCP
clients for the authorization code grant only, not for the device authorization grant
([ADR-0166](../adr/0166-device-authorization-is-unified-on-hydra-native-rfc-8628-and-mcp-uses-it.md)).
On a host without one, use a ServiceAccount (above).

## Working with minerva as an agent

The server tells the agent the essentials when it connects (`services/mcp-adapter/instructions.go`),
so a task can be given in plain words. What follows is for the person who sets the agent up and
reviews its work.

**Temporary work goes in a Task.** An Environment created with a `task_id` is deleted, with what is
in it, when the Task expires (24 hours by default, 7 days at most) or is closed. Expiry needs no
confirmation. Closing is a destructive tool and asks for one (below), so an unattended agent can only
leave the cleanup to expiry. Resources that belong to the Project itself (buckets, secrets, Pub/Sub
topics, registry repositories) are not deleted with a Task
([ADR-0157](../adr/0157-tasks-are-project-service-resources-and-clean-up-what-they-own.md)).

**Deletes ask a person.** Destructive tools need MCP elicitation on protocol 2026-07-28 or later. A
host without it, or on an older protocol, does not see them; delete with the CLI or the Web Console. A host that declares it but runs unattended (for example `claude -p`) cancels the
confirmation, so the tool fails and nothing is deleted.

**Waiting.** `wait_for_resource` waits up to 50 seconds for a resource that reports the common
status, and returns early when nothing will change without a person. Job runs, logs and resources
without that status cannot be waited for. A read that fails for a moment is retried; an error from
the tool means it kept failing until the time ran out, or that reading again would not help.

**Trying code.** A Workspace is a disposable container for commands and files. It has no network
unless created with internet access. Command lines are kept in the audit log, so pass secrets as
files. Running commands needs its own role
([ADR-0161](../adr/0161-workspaces-are-gvisor-pods-run-over-kube-exec-with-no-network.md)).

**Saving results.** `storage_put_object`, `storage_get_object` and `storage_list_objects` write and
read objects of at most 256 KiB in a bucket of the Project, with no S3 client; there is no tool to
delete one. Create the bucket without `task_id` to keep what is in it after the work. Reading needs
`storage.objects.read` and `storage.data.read`, writing the matching `.write` keys, so a custom role
without `storage.objects.*` keeps this path closed
([ADR-0167](../adr/0167-small-objects-are-read-and-written-through-the-storage-service-for-agents.md)).

**Secrets.** No tool reads or writes a secret value. A person adds it, and a config refers to it by
name (`secret_refs`).

**Retrying.** `application_create_application`, `job_run_job`, `build_trigger_build`,
`function_deploy_function` and `pub_sub_publish_message` accept a `request_id`: the same value
returns the first result instead of doing the work twice. Other create tools run again when resent.

**Rate limit.** Each of your MCP clients is limited to 300 calls a minute and 3,000 an hour, and all
of them together to 900 a minute and 9,000 an hour
([ADR-0162](../adr/0162-mcp-calls-are-rate-limited-per-user-and-client-in-forwardauth.md)); a refused
call says how long to wait. A wait reads the resource every 2 seconds, so it counts up to about 25
calls.

**Tool list size.** The server returns every tool, which is tens of thousands of tokens for a client
that loads them all. Use a client that searches tools on demand
([ADR-0160](../adr/0160-mcp-tool-discovery-is-left-to-the-client.md)).

## Local development

Point a host at `http://localhost:8443` (Tenant tools) or `http://localhost:8444`
(Tenant+Operator tools, ADR-0036) after `make dev`; the host registers its own client
([CONTRIBUTING.md](../CONTRIBUTING.md#connecting-an-mcp-host-locally)). The Kind stack has no
documented way to connect a host yet.
