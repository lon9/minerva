import { Code, ConnectError, createClient } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";
import { ApplicationService } from "@minerva/api-client/src/gen/paas/application/v1/application_pb.js";
import { IamAdminService } from "@minerva/api-client/src/gen/paas/iam/v1/iam_admin_pb.js";
import { OrganizationService } from "@minerva/api-client/src/gen/paas/organization/v1/organization_pb.js";
import { ProjectService } from "@minerva/api-client/src/gen/paas/project/v1/project_pb.js";
import { WorkloadObservabilityService } from "@minerva/api-client/src/gen/paas/workloadobs/v1/workloadobs_pb.js";
import { setupServer } from "msw/node";
import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import { createMockController } from "./handlers";

const BASE = "http://mock.test";
const controller = createMockController();
const server = setupServer(...controller.handlers);
const projects = createClient(ProjectService, createConnectTransport({ baseUrl: BASE }));

beforeAll(() => server.listen({ onUnhandledFrame: "error" }));
afterEach(() => controller.reset());
afterAll(() => server.close());

describe("mock handlers", () => {
  it("answers a unary RPC with generated data", async () => {
    const res = await projects.listProjects({});
    expect(res.projects.length).toBeGreaterThanOrEqual(2);
  });

  it("echoes the request *_id into the resource id so list -> detail works", async () => {
    const res = await projects.getProject({ projectId: "11111111-1111-4111-8111-111111111111" });
    expect(res.projectId).toBe("11111111-1111-4111-8111-111111111111");
  });

  it("remembers ids from earlier requests so parent/child scopes stay consistent", async () => {
    const orgId = "22222222-2222-4222-8222-222222222222";
    const orgs = createClient(OrganizationService, createConnectTransport({ baseUrl: BASE }));
    await orgs.getOrganization({ organizationId: orgId });
    const project = await projects.getProject({ projectId: "33333333-3333-4333-8333-333333333333" });
    expect(project.organizationId).toBe(orgId);
    expect(project.projectId).toBe("33333333-3333-4333-8333-333333333333");
  });

  it("applies a partial override on top of generated data", async () => {
    controller.override("paas.project.v1.ProjectService/GetProject", { name: "長いプロジェクト名" });
    const res = await projects.getProject({ projectId: "p" });
    expect(res.name).toBe("長いプロジェクト名");
    expect(res.createdBy).not.toBe("");
  });

  it("supports a function override that sees the request", async () => {
    controller.override("paas.project.v1.ProjectService/GetProject", (req) => ({
      name: `n-${(req as unknown as { projectId: string }).projectId}`,
    }));
    const res = await projects.getProject({ projectId: "abc" });
    expect(res.name).toBe("n-abc");
  });

  it("returns empty lists in the empty state", async () => {
    controller.setState("paas.project.v1.ProjectService/ListProjects", "empty");
    const res = await projects.listProjects({});
    expect(res.projects).toHaveLength(0);
  });

  it("fails with a Connect error in the error state", async () => {
    controller.setState("paas.project.v1.ProjectService/ListProjects", "error");
    const err = await projects.listProjects({}).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ConnectError);
    expect((err as ConnectError).code).toBe(Code.Internal);
  });

  it("fails with PermissionDenied in the denied state", async () => {
    controller.setState("paas.project.v1.ProjectService/ListProjects", "denied");
    const err = await projects.listProjects({}).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ConnectError);
    expect((err as ConnectError).code).toBe(Code.PermissionDenied);
  });

  it("returns many list items in the many state", async () => {
    controller.setState("paas.project.v1.ProjectService/ListProjects", "many");
    const res = await projects.listProjects({});
    expect(res.projects.length).toBeGreaterThanOrEqual(50);
    expect(new Set(res.projects.map((p) => p.projectId)).size).toBe(res.projects.length);
  });

  it("never resolves in the loading state", async () => {
    controller.setState("paas.project.v1.ProjectService/ListProjects", "loading");
    const outcome = await Promise.race([
      projects.listProjects({}).then(() => "resolved"),
      new Promise((r) => setTimeout(() => r("pending"), 200)),
    ]);
    expect(outcome).toBe("pending");
  });

  it("keeps a server-streaming RPC open without events instead of failing", async () => {
    const abort = new AbortController();
    const pending = fetch(`${BASE}/paas.notification.v1.NotificationService/WatchNotifications`, {
      method: "POST",
      headers: { "Content-Type": "application/connect+json" },
      body: "{}",
      signal: abort.signal,
    }).then(() => "responded");
    const outcome = await Promise.race([pending, new Promise((r) => setTimeout(() => r("open"), 200))]);
    abort.abort();
    await pending.catch(() => undefined);
    expect(outcome).toBe("open");
  });

  it("streams the scripted log lines of GetWorkloadLogs and then ends", async () => {
    const obs = createClient(WorkloadObservabilityService, createConnectTransport({ baseUrl: BASE }));
    const lines: string[] = [];
    for await (const entry of obs.getWorkloadLogs({ workloadId: "w" })) lines.push(entry.message);
    expect(lines).toContain("server listening on :8080");
    expect(lines.length).toBeGreaterThanOrEqual(2);
  });

  describe("defaults", () => {
    const LIST_ENABLED = "paas.project.v1.ProjectService/ListEnabledServices";
    const EXPECTED_SERVICES = [
      "application",
      "build",
      "release",
      "config",
      "function",
      "database",
      "storage",
      "registry",
      "pubsub",
      "kv",
      "workspace",
      "secret",
      "ai",
    ];

    it("enables every OPT_IN service the Console gates on by default", async () => {
      const res = await projects.listEnabledServices({ projectId: "p" });
      expect(res.enabledServices.map((s) => s.serviceName)).toEqual(EXPECTED_SERVICES);
    });

    it("keeps defaults after reset()", async () => {
      controller.override(LIST_ENABLED, { enabledServices: [] });
      controller.reset();
      const res = await projects.listEnabledServices({ projectId: "p" });
      expect(res.enabledServices).toHaveLength(EXPECTED_SERVICES.length);
    });

    it("lets an override take precedence over a default", async () => {
      controller.override(LIST_ENABLED, { enabledServices: [{ serviceName: "storage" }] });
      const res = await projects.listEnabledServices({ projectId: "p" });
      expect(res.enabledServices.map((s) => s.serviceName)).toEqual(["storage"]);
    });
  });

  describe("resource store (Create/List/Get/Delete by convention)", () => {
    const transport = createConnectTransport({ baseUrl: BASE });
    const apps = createClient(ApplicationService, transport);
    const iam = createClient(IamAdminService, transport);
    const scope = { projectId: "proj-1", environmentId: "env-1" };

    it("shows a created Application at the top of its List with the requested fields", async () => {
      const created = await apps.createApplication({ ...scope, displayName: "My App", name: "my-app" });
      const list = await apps.listApplications(scope);
      expect(created.displayName).toBe("My App");
      expect(list.applications[0]?.applicationId).toBe(created.applicationId);
      expect(list.applications[0]?.displayName).toBe("My App");
      expect(list.applications.length).toBeGreaterThan(1);
    });

    it("returns the stored resource from Get", async () => {
      const created = await apps.createApplication({ ...scope, displayName: "Stored" });
      const got = await apps.getApplication({ ...scope, applicationId: created.applicationId });
      expect(got.displayName).toBe("Stored");
    });

    it("keeps generated data for ids that were never created", async () => {
      const got = await apps.getApplication({ ...scope, applicationId: "never-created" });
      expect(got.applicationId).toBe("never-created");
    });

    it("lists a created resource only under the scope it was created in", async () => {
      await apps.createApplication({ ...scope, displayName: "Scoped" });
      const other = await apps.listApplications({ projectId: "proj-1", environmentId: "env-2" });
      expect(other.applications.map((a) => a.displayName)).not.toContain("Scoped");
    });

    it("works for resources whose primary key is `id` (ServiceAccount)", async () => {
      const created = await iam.createServiceAccount({ projectId: "proj-1", name: "ci-bot" });
      const list = await iam.listServiceAccounts({ projectId: "proj-1" });
      expect(list.serviceAccounts[0]?.serviceAccountId).toBe(created.serviceAccount?.serviceAccountId);
      expect(list.serviceAccounts[0]?.name).toBe("ci-bot");
    });

    it("removes a deleted resource from List", async () => {
      const created = await iam.createServiceAccount({ projectId: "proj-1", name: "tmp" });
      await iam.deleteServiceAccount({ serviceAccountId: created.serviceAccount!.serviceAccountId });
      const list = await iam.listServiceAccounts({ projectId: "proj-1" });
      expect(list.serviceAccounts.map((s) => s.serviceAccountId)).not.toContain(
        created.serviceAccount!.serviceAccountId,
      );
    });

    it("forgets created resources on reset()", async () => {
      await apps.createApplication({ ...scope, displayName: "Gone" });
      controller.reset();
      const list = await apps.listApplications(scope);
      expect(list.applications.map((a) => a.displayName)).not.toContain("Gone");
    });

    it("does not add stored resources to an empty-state List", async () => {
      await apps.createApplication({ ...scope, displayName: "Hidden" });
      controller.setState("paas.application.v1.ApplicationService/ListApplications", "empty");
      expect((await apps.listApplications(scope)).applications).toHaveLength(0);
    });
  });

  it("reset restores defaults", async () => {
    controller.setState("paas.project.v1.ProjectService/ListProjects", "empty");
    controller.reset();
    expect((await projects.listProjects({})).projects.length).toBeGreaterThan(0);
  });
});
