# TypeScript SDK guide

`minerva-paas-sdk` (`sdk/typescript`) for Node.js 22 and later. It is not on npm yet. Credential resolution order, paging and waiting behave the same as in the Go SDK.

## Authentication

`Resolver` looks for credentials in this order: an explicitly specified ServiceAccount, environment variables (`MINERVA_SERVICE_ACCOUNT_CLIENT_ID`/`_SECRET`), Workload Identity (inside a Function), a stored ServiceAccount, and a stored User `refresh_token`. Credentials are stored in `~/.config/minerva/credentials.json`, shared with the CLI (it must have mode `0600`).

```ts
import { Resolver, Store, createClient, projectClient } from "minerva-paas-sdk";

const client = createClient({
  endpoint: "https://gateway.example.com",
  tokenSource: new Resolver({
    store: new Store(),
    profile: "default",
    tokenUrl: "https://hydra.example.com/oauth2/token",
    deviceFlowClientId: "minerva-cli",
  }),
});

for await (const p of projectClient(client).listProjects()) console.log(p.projectId);
```

- List methods return an `AsyncGenerator`, and the SDK advances `page_token`. If you `break`, no further pages are fetched.
- A 401 becomes a `ConnectError` with `Code.Unauthenticated`.
- Each unary call has a 30-second deadline (change it with `callTimeoutMs`; streams have no deadline).
