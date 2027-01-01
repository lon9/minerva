# @minerva/sdk (TypeScript, Node.js)

Minerva SDK for Node.js 22+ ([ADR-0152](../../docs/adr/0152-sdk-languages-typescript-and-python-first-aligned-with-function-runtimes.md)). Not published yet.

- `src/gen/` is produced by `buf generate` from `proto/paas/**`. Do not edit it.
- Shared behavior with the other SDKs: [sdk-common-behavior.md](../../docs/design/sdk-common-behavior.md).
- The SDK must not import this repository's `pkg/` or `services/` (`src/importconstraint.test.ts`).

```ts
import { createClient } from "@minerva/sdk";
import { ProjectService } from "./gen/paas/project/v1/project_pb.js"; // service wrappers and re-exports arrive in Phase 3

const client = createClient({ endpoint: "https://gateway.example.com", token: "..." });
const projects = client.service(ProjectService);
```

```sh
pnpm --filter @minerva/sdk test
pnpm --filter @minerva/sdk typecheck
```
