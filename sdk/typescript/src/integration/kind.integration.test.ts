// Integration test against the Kind dev stack (ADR-0152 Phase 4).
//
//   MINERVA_SDK_IT=1 pnpm --filter minerva-paas-sdk test src/integration
//
// Needs the port-forwards from `deploy/dev/cluster/stack.sh forward` (8000, 4444) and a CLI login
// for the `kind` profile (`minerva auth login --profile kind`). Without MINERVA_SDK_IT it is skipped.
import { Code, ConnectError } from "@connectrpc/connect";
import { describe, expect, it } from "vitest";
import { applicationClient, createClient, projectClient, Resolver, Store } from "../index.js";
import { loadProfile, type ProfileConfig } from "./profile.js";

const enabled = process.env.MINERVA_SDK_IT === "1";
const profileName = process.env.MINERVA_SDK_IT_PROFILE ?? "kind";

describe.skipIf(!enabled)("Kind stack", () => {
  const cfg = enabled ? loadProfile(profileName) : ({} as ProfileConfig);
  const resolver = () =>
    new Resolver({
      store: new Store(),
      profile: profileName,
      tokenUrl: cfg.tokenUrl,
      deviceFlowClientId: cfg.clientId,
    });
  const client = () => createClient({ endpoint: cfg.endpoint, tokenSource: resolver() });

  it("resolves a saved user token and lists projects through the Gateway", async () => {
    const projects = projectClient(client());

    const ids: string[] = [];
    for await (const p of projects.listProjects({ pageSize: 1 })) ids.push(p.projectId);

    expect(ids.length).toBeGreaterThan(0);
    expect(new Set(ids).size).toBe(ids.length);
  });

  it("reads a project, its environments and their applications", async () => {
    const c = client();
    const projects = projectClient(c);
    const apps = applicationClient(c);
    const first = await projects.listProjects({ pageSize: 1 }).next();
    const projectId = first.value?.projectId as string;

    const project = await projects.getProject({ projectId });
    const envs = [];
    for await (const e of projects.listEnvironments({ projectId })) envs.push(e);
    for (const e of envs) {
      for await (const a of apps.listApplications({ projectId, environmentId: e.environmentId })) {
        expect(a.applicationId).not.toBe("");
      }
    }

    expect(project.projectId).toBe(projectId);
  });

  it("maps a rejected bearer token to unauthenticated", async () => {
    const bad = createClient({ endpoint: cfg.endpoint, token: "not-a-valid-token" });

    const err = await projectClient(bad)
      .getProject({ projectId: "unused" })
      .catch((e: unknown) => e);

    expect(err).toBeInstanceOf(ConnectError);
    expect((err as ConnectError).code).toBe(Code.Unauthenticated);
  });
});
