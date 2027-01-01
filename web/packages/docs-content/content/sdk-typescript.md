# TypeScript SDK guide

[`minerva-paas-sdk`](https://www.npmjs.com/package/minerva-paas-sdk) (`sdk/typescript`) for Node.js 22 and later: `npm install minerva-paas-sdk`. Credential resolution order, paging and waiting behave the same as in the Go SDK.

## Authentication

`Resolver` looks for credentials in this order: an explicitly specified ServiceAccount, environment variables (`MINERVA_SERVICE_ACCOUNT_CLIENT_ID`/`_SECRET`), Workload Identity (inside an Application, a Job or a Function, and only when `gatewayUrl` is set), a stored ServiceAccount, and a stored User `refresh_token`. Credentials are stored in `~/.config/minerva/credentials.json`, shared with the CLI (it must have mode `0600`).

```ts
import { Resolver, Store, createClient, projectClient } from "minerva-paas-sdk";

const endpoint = "https://gateway.example.com";
const client = createClient({
  endpoint,
  tokenSource: new Resolver({
    store: new Store(),
    profile: "default",
    tokenUrl: "https://hydra.example.com/oauth2/token",
    deviceFlowClientId: "minerva-cli",
    gatewayUrl: endpoint,
  }),
});

for await (const p of projectClient(client).listProjects()) console.log(p.projectId);
```

In code that only ever runs on Minerva, use Workload Identity directly. The platform sets `MINERVA_API_URL`:

```ts
import { WorkloadIdentity, createClient } from "minerva-paas-sdk";

const endpoint = process.env.MINERVA_API_URL;
if (!endpoint) throw new Error("MINERVA_API_URL is not set");
const client = createClient({ endpoint, tokenSource: new WorkloadIdentity(endpoint) });
```

Make one client per process and share it: the token the platform mounts can be exchanged only once.

- List methods return an `AsyncGenerator`, and the SDK advances `page_token`. If you `break`, no further pages are fetched.
- A 401 becomes a `ConnectError` with `Code.Unauthenticated`.
- Each unary call has a 30-second deadline (change it with `callTimeoutMs`; streams have no deadline).
