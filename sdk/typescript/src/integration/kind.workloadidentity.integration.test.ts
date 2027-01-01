// Workload Identity against the Kind dev stack (ADR-0152 Phase 4).
//
//   MINERVA_SDK_IT=1 pnpm --filter minerva-paas-sdk test src/integration/kind.workloadidentity
//
// Deploys a Node Function, binds its ServiceAccount to a read-only Role, takes the projected token out
// of the running Pod with kubectl and runs the SDK's WorkloadIdentity on the host against the real IAM
// and Gateway. A Secret is refused until secret.accessor is granted (ADR-0153). The SDK itself does not run inside the Pod: an inline source is capped at 64KB
// (services/build/validation_inline.go) and the bundled SDK is ~145KB, and the SDK is not published.
import { execFileSync } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Code, ConnectError } from "@connectrpc/connect";
import { afterAll, describe, expect, it } from "vitest";
import { ResourcePhase } from "../gen/paas/common/v1/status_pb.js";
import { FunctionAuth } from "../gen/paas/function/v1/function_pb.js";
import { PrincipalType } from "../gen/paas/iam/v1/common_pb.js";
import {
  createClient,
  functionClient,
  iamClient,
  organizationClient,
  projectClient,
  Resolver,
  Store,
  secretClient,
  WorkloadIdentity,
} from "../index.js";
import { loadProfile, type ProfileConfig } from "./profile.js";

const enabled = process.env.MINERVA_SDK_IT === "1";
const profileName = process.env.MINERVA_SDK_IT_PROFILE ?? "kind";
const kubeContext = process.env.MINERVA_SDK_IT_KUBE_CONTEXT ?? "kind-minerva-dev";
const TOKEN_PATH = "/var/run/secrets/minerva/workload-identity/token";
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

async function eventually<T>(what: string, timeoutMs: number, fn: () => Promise<T | undefined>): Promise<T> {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const v = await fn().catch((e) => (Date.now() > deadline ? Promise.reject(e) : undefined));
    if (v !== undefined) return v;
    if (Date.now() > deadline) throw new Error(`timed out waiting for ${what}`);
    await sleep(3000);
  }
}

describe.skipIf(!enabled)("Kind stack: Workload Identity", () => {
  const cfg: ProfileConfig = enabled ? loadProfile(profileName) : ({} as ProfileConfig);
  // describe bodies run even when skipped, so build the client only when the suite is enabled.
  const user = enabled
    ? createClient({
        endpoint: cfg.endpoint,
        tokenSource: new Resolver({
          store: new Store(),
          profile: profileName,
          tokenUrl: cfg.tokenUrl,
          deviceFlowClientId: cfg.clientId,
        }),
      })
    : (undefined as never);
  const dir = enabled ? mkdtempSync(join(tmpdir(), "sdk-wi-")) : "";
  let projectId = "";
  afterAll(async () => {
    if (dir) rmSync(dir, { recursive: true, force: true });
    if (projectId)
      await projectClient(user)
        .deleteProject({ projectId })
        .catch(() => undefined);
  });

  it("exchanges the projected token of a deployed Function and calls the API as its ServiceAccount", {
    timeout: 20 * 60_000,
  }, async () => {
    // Arrange: Project, Environment, Function and its inline Node source.
    const projects = projectClient(user);
    const functions = functionClient(user);
    const iam = iamClient(user);
    const org = (await organizationClient(user).listOrganizations().next()).value;
    const project = await projects.createProject({
      name: `sdk-wi-${Date.now() % 1_000_000}`,
      organizationId: org?.organizationId ?? "",
    });
    projectId = project.projectId;
    for (const name of ["registry", "build", "function", "secret"])
      await projects.enableService({ projectId, serviceName: name });
    const environmentId = (await projects.createEnvironment({ projectId, name: "dev" })).environmentId;
    const fn = await eventually("function to be creatable", 120_000, () =>
      functions
        .createFunction({
          projectId,
          environmentId,
          name: "hello",
          settings: { displayName: "hello", invocationAuth: FunctionAuth.PUBLIC },
        })
        .catch((e) => {
          if (e instanceof ConnectError && e.code === Code.FailedPrecondition) return undefined;
          throw e;
        }),
    );
    await functions.deployFunction({
      projectId,
      environmentId,
      functionId: fn.functionId,
      entryPoint: "hello",
      runtime: "nodejs",
      source: {
        source: {
          case: "inline",
          value: {
            files: [
              {
                path: "package.json",
                content:
                  '{"name":"hello","version":"1.0.0","dependencies":{"@google-cloud/functions-framework":"^3.4.0"}}',
              },
              {
                path: "index.js",
                content: "require('@google-cloud/functions-framework').http('hello', (q, r) => r.send('ok'));\n",
              },
            ],
          },
        },
      },
    });

    // Arrange: the Function's ServiceAccount may read this Project and nothing else.
    const sa = (await iam.createServiceAccount({ projectId, name: "wi-reader", skipClientCredentials: true }))
      .serviceAccount;
    const serviceAccountId = sa?.serviceAccountId ?? "";
    await iam.createWorkloadIdentityBinding({ projectId, serviceAccountId, environmentId, functionId: fn.functionId });
    const role = await iam.createCustomRole({
      projectId,
      name: "project-reader",
      permissionKeys: ["project.projects.read"],
    });
    await iam.createRoleBinding({
      projectId,
      roleId: role.roleId,
      principal: { principalType: PrincipalType.SERVICE_ACCOUNT, principalId: serviceAccountId },
    });
    const secrets = secretClient(user);
    const secret = await eventually("the secret service to be enabled", 120_000, () =>
      secrets.createSecret({ projectId, name: "wi-key" }).catch((e) => {
        if (e instanceof ConnectError && e.code === Code.FailedPrecondition) return undefined;
        throw e;
      }),
    );
    await secrets.addSecretVersion({ projectId, secretId: secret.secretId, data: new TextEncoder().encode("s3cret") });
    await eventually("the Function version to be ready", 10 * 60_000, async () => {
      for await (const v of functions.listFunctionVersions({ projectId, environmentId, functionId: fn.functionId })) {
        if (v.status?.phase === ResourcePhase.FAILED) throw new Error("the Build of the Function failed");
        return v.status?.phase === ResourcePhase.AVAILABLE ? true : undefined;
      }
      return undefined;
    });

    // Act: take the projected token out of the Pod and exchange it with the SDK.
    const namespace = `env-${environmentId}`;
    const kubectl = (...args: string[]) =>
      execFileSync("kubectl", ["--context", kubeContext, "-n", namespace, ...args], { encoding: "utf8" });
    const token = await eventually("a Function Pod with the projected token", 3 * 60_000, async () => {
      try {
        const pod = kubectl(
          "get",
          "pods",
          "-l",
          `paas.dev/workload-id=${fn.functionId}`,
          "-o",
          "jsonpath={.items[0].metadata.name}",
        ).trim();
        return pod ? kubectl("exec", pod, "-c", "app", "--", "cat", TOKEN_PATH).trim() || undefined : undefined;
      } catch (e) {
        console.warn("pod lookup:", String(e).split("\n")[0]);
        return undefined;
      }
    });
    const tokenFile = join(dir, "token");
    writeFileSync(tokenFile, token, { mode: 0o600 });
    const wi = createClient({ endpoint: cfg.endpoint, tokenSource: new WorkloadIdentity(cfg.endpoint, tokenFile) });
    const got = await projectClient(wi).getProject({ projectId });
    const visible: string[] = [];
    for await (const p of projectClient(wi).listProjects({})) visible.push(p.projectId);

    const wiSecrets = secretClient(wi, { cacheTtlMs: 0 });
    const read = () => wiSecrets.accessSecretVersion({ projectId, secretName: "wi-key" });
    await expect(read()).rejects.toMatchObject({ code: Code.PermissionDenied });
    let accessor = "";
    for await (const r of iam.listRoles({ projectId })) if (r.name === "secret.accessor") accessor = r.roleId;
    await iam.createRoleBinding({
      projectId,
      roleId: accessor,
      principal: { principalType: PrincipalType.SERVICE_ACCOUNT, principalId: serviceAccountId },
    });
    const value = await eventually("the accessor grant to apply", 120_000, () =>
      read().catch((e) => {
        if (e instanceof ConnectError && e.code === Code.PermissionDenied) return undefined;
        throw e;
      }),
    );

    // Assert: it acts as the bound ServiceAccount, and sees no other Project.
    expect(new TextDecoder().decode(value.data)).toBe("s3cret");
    expect(got.projectId).toBe(projectId);
    expect(visible.every((id) => id === projectId)).toBe(true);
  });
});
