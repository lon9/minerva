# minerva-paas-sdk (TypeScript, Node.js)

Node.js SDK for the minerva PaaS control plane, for Node.js 22 and later (ES modules).

**Pre-release (0.x): any release may contain breaking changes.** Pin a version.

```sh
npm install minerva-paas-sdk
```

```ts
import { createClient, projectClient } from "minerva-paas-sdk";

const token = process.env.MINERVA_TOKEN;
if (!token) throw new Error("MINERVA_TOKEN is not set");

const client = createClient({ endpoint: "https://gateway.example.com", token });
for await (const project of projectClient(client).listProjects()) console.log(project.name);
```

Generated message types and schemas are exported under `gen/<service>/v1/<file>_pb`:

```ts
import { ProjectSchema } from "minerva-paas-sdk/gen/project/v1/project_pb";
```

To use stored credentials, a ServiceAccount or Workload Identity instead of a fixed token, see the
[TypeScript SDK guide](https://github.com/lon9/minerva/blob/main/web/packages/docs-content/content/sdk-typescript.md).

## Developing

- `src/gen/` is produced by `buf generate` from `proto/paas/**`. Do not edit it.
- Behaviour shared with the other SDKs is in [sdk-common-behavior.md](https://github.com/lon9/minerva/blob/main/docs/design/sdk-common-behavior.md).
- The SDK must not import this repository's `pkg/` or `services/` (`src/importconstraint.test.ts`).

```sh
pnpm --filter minerva-paas-sdk test
pnpm --filter minerva-paas-sdk typecheck
pnpm --filter minerva-paas-sdk build
```
