import { afterEach, describe, expect, test } from "vitest";
import { AiService } from "../gen/paas/ai/v1/ai_pb.js";
import { ApplicationService } from "../gen/paas/application/v1/application_pb.js";
import { JobService } from "../gen/paas/application/v1/job_pb.js";
import { AuditService } from "../gen/paas/audit/v1/audit_pb.js";
import { BuildService } from "../gen/paas/build/v1/build_pb.js";
import { ResourcePhase } from "../gen/paas/common/v1/status_pb.js";
import { MeteringService } from "../gen/paas/metering/v1/metering_pb.js";
import { OrganizationService } from "../gen/paas/organization/v1/organization_pb.js";
import { RegistryService } from "../gen/paas/registry/v1/registry_pb.js";
import { ReleaseService } from "../gen/paas/release/v1/release_pb.js";
import { RoutingService } from "../gen/paas/routing/v1/routing_pb.js";
import { WorkloadObservabilityService } from "../gen/paas/workloadobs/v1/workloadobs_pb.js";
import { aiClient } from "./ai.js";
import { applicationClient } from "./application.js";
import { auditClient } from "./audit.js";
import { buildClient } from "./build.js";
import { meteringClient } from "./metering.js";
import { organizationClient } from "./organization.js";
import { registryClient } from "./registry.js";
import { releaseClient } from "./release.js";
import { routingClient } from "./routing.js";
import { serveForTest } from "./testserver.js";
import { workloadobsClient } from "./workloadobs.js";

const closers: (() => Promise<void>)[] = [];
afterEach(async () => {
  await Promise.all(closers.splice(0).map((c) => c()));
});

async function serve<T extends Parameters<typeof serveForTest>[0]>(
  service: T,
  impl: Parameters<typeof serveForTest<T>>[1],
) {
  const { client, close } = await serveForTest(service, impl);
  closers.push(close);
  return client;
}

const status = (phase: ResourcePhase, reason = "") => ({ phase, reason });

describe("organizationClient", () => {
  test("listMembers follows pages and removeMember resolves to undefined", async () => {
    // Arrange
    const o = organizationClient(
      await serve(OrganizationService, {
        listMembers: (req) =>
          req.pageToken
            ? { members: [{ principalId: "b" }], nextPageToken: "" }
            : { members: [{ principalId: "a" }], nextPageToken: "n" },
        removeMember: () => ({}),
      }),
    );

    // Act
    const ids: string[] = [];
    for await (const m of o.listMembers({ organizationId: "o" })) ids.push(m.principalId);
    const out = await o.removeMember({ organizationId: "o", principalId: "a" });

    // Assert
    expect(ids).toEqual(["a", "b"]);
    expect(out).toBeUndefined();
  });

  test("listOrganizations pages with no arguments", async () => {
    // Arrange
    const o = organizationClient(
      await serve(OrganizationService, { listOrganizations: () => ({ organizations: [{ organizationId: "o" }] }) }),
    );

    // Act
    const ids: string[] = [];
    for await (const x of o.listOrganizations()) ids.push(x.organizationId);

    // Assert
    expect(ids).toEqual(["o"]);
  });
});

describe("auditClient", () => {
  test("listAuditEvents pages and getArchiveSigningKeys unwraps keys", async () => {
    // Arrange
    const a = auditClient(
      await serve(AuditService, {
        listAuditEvents: (req) =>
          req.pageToken
            ? { events: [{ auditEventId: "2" }], nextPageToken: "" }
            : { events: [{ auditEventId: "1" }], nextPageToken: "n" },
        getArchiveSigningKeys: () => ({ keys: [{ keyId: "k" }] }),
      }),
    );

    // Act
    const ids: string[] = [];
    for await (const e of a.listAuditEvents({ projectId: "p" })) ids.push(e.auditEventId);
    const keys = await a.getArchiveSigningKeys({ projectId: "p" });

    // Assert
    expect(ids).toEqual(["1", "2"]);
    expect(keys.map((k) => k.keyId)).toEqual(["k"]);
  });
});

describe("meteringClient", () => {
  test("listMeters unwraps and getProjectUsage returns the response", async () => {
    // Arrange
    const m = meteringClient(
      await serve(MeteringService, {
        listMeters: () => ({ meters: [{ name: "cpu" }] }),
        getProjectUsage: () => ({}),
      }),
    );

    // Act
    const meters = await m.listMeters({ projectId: "p" });
    const usage = await m.getProjectUsage({ projectId: "p" });

    // Assert
    expect(meters.map((x) => x.name)).toEqual(["cpu"]);
    expect(usage).toBeDefined();
  });
});

describe("registryClient", () => {
  test("lists are paged, deleteRepository returns the tag count", async () => {
    // Arrange
    const r = registryClient(
      await serve(RegistryService, {
        listRepositories: (req) =>
          req.pageToken ? { repositories: ["b"], nextPageToken: "" } : { repositories: ["a"], nextPageToken: "n" },
        listTags: () => ({ tags: ["v1"], nextPageToken: "" }),
        deleteRepository: () => ({ deletedTagCount: 3 }),
        deleteTag: () => ({}),
      }),
    );

    // Act
    const repos: string[] = [];
    for await (const x of r.listRepositories({ projectId: "p" })) repos.push(x);
    const tags: string[] = [];
    for await (const x of r.listTags({ projectId: "p", repositoryName: "a" })) tags.push(x);
    const n = await r.deleteRepository({ projectId: "p", repositoryName: "a" });
    const out = await r.deleteTag({ projectId: "p", repositoryName: "a", tagName: "v1" });

    // Assert
    expect(repos).toEqual(["a", "b"]);
    expect(tags).toEqual(["v1"]);
    expect(n).toBe(3);
    expect(out).toBeUndefined();
  });
});

describe("buildClient", () => {
  test("getBuildLogs returns the content and followBuildLogs yields the chunks", async () => {
    // Arrange
    const b = buildClient(
      await serve(BuildService, {
        getBuildLogs: () => ({ content: "all" }),
        async *followBuildLogs() {
          yield { content: "a" };
          yield { content: "b" };
        },
      }),
    );

    // Act
    const logs = await b.getBuildLogs({ projectId: "p", environmentId: "e", buildId: "b" });
    const chunks: string[] = [];
    for await (const c of b.followBuildLogs({ projectId: "p", environmentId: "e", buildId: "b" })) chunks.push(c);

    // Assert
    expect(logs).toBe("all");
    expect(chunks).toEqual(["a", "b"]);
  });

  test("waitBuild polls until the build settles and returns a Failed build without throwing", async () => {
    // Arrange
    let calls = 0;
    const b = buildClient(
      await serve(BuildService, {
        getBuild: () => ({
          buildId: "b",
          status: ++calls < 3 ? status(ResourcePhase.IN_PROGRESS, "Running") : status(ResourcePhase.FAILED),
        }),
      }),
    );

    // Act
    const build = await b.waitBuild({ projectId: "p", environmentId: "e", buildId: "b" }, { intervalMs: 1 });

    // Assert
    expect(calls).toBe(3);
    expect(build.status?.phase).toBe(ResourcePhase.FAILED);
  });

  test("listBuilds follows pages", async () => {
    // Arrange
    const b = buildClient(
      await serve(BuildService, {
        listBuilds: (req) =>
          req.pageToken
            ? { builds: [{ buildId: "2" }], nextPageToken: "" }
            : { builds: [{ buildId: "1" }], nextPageToken: "n" },
      }),
    );

    // Act
    const ids: string[] = [];
    for await (const x of b.listBuilds({ projectId: "p", environmentId: "e" })) ids.push(x.buildId);

    // Assert
    expect(ids).toEqual(["1", "2"]);
  });
});

describe("releaseClient", () => {
  test("waitRelease stops when the release is blocked on the user", async () => {
    // Arrange
    let calls = 0;
    const r = releaseClient(
      await serve(ReleaseService, {
        getRelease: () => ({
          releaseId: "r",
          status:
            ++calls < 2
              ? status(ResourcePhase.IN_PROGRESS, "Pending")
              : status(ResourcePhase.IN_PROGRESS, "ImagePullFailed"),
        }),
      }),
    );

    // Act
    const rel = await r.waitRelease({ projectId: "p", environmentId: "e", releaseId: "r" }, { intervalMs: 1 });

    // Assert
    expect(calls).toBe(2);
    expect(rel.status?.reason).toBe("ImagePullFailed");
  });

  test("waitRelease returns once available, and listReleases pages", async () => {
    // Arrange
    const r = releaseClient(
      await serve(ReleaseService, {
        getRelease: () => ({ releaseId: "r", status: status(ResourcePhase.AVAILABLE) }),
        listReleases: () => ({ releases: [{ releaseId: "r" }], nextPageToken: "" }),
      }),
    );

    // Act
    const rel = await r.waitRelease({ projectId: "p", environmentId: "e", releaseId: "r" });
    const ids: string[] = [];
    for await (const x of r.listReleases({ projectId: "p", environmentId: "e" })) ids.push(x.releaseId);

    // Assert
    expect(rel.status?.phase).toBe(ResourcePhase.AVAILABLE);
    expect(ids).toEqual(["r"]);
  });
});

describe("routingClient", () => {
  test("listCustomDomains pages and getLimits unwraps", async () => {
    // Arrange
    const r = routingClient(
      await serve(RoutingService, {
        listCustomDomains: () => ({ customDomains: [{ customDomainId: "d" }], nextPageToken: "" }),
        getLimits: () => ({ limits: [{ resource: "custom_domains", limit: 5 }] }),
      }),
    );

    // Act
    const ids: string[] = [];
    for await (const d of r.listCustomDomains({ projectId: "p" })) ids.push(d.customDomainId);
    const limits = await r.getLimits({ projectId: "p" });

    // Assert
    expect(ids).toEqual(["d"]);
    expect(limits).toHaveLength(1);
  });
});

describe("workloadobsClient", () => {
  test("logs stream, queries and metrics unwrap", async () => {
    // Arrange
    const w = workloadobsClient(
      await serve(WorkloadObservabilityService, {
        async *getWorkloadLogs() {
          yield { message: "x" };
          yield { message: "y" };
        },
        queryWorkloadLogs: () => ({ entries: [{ message: "q" }] }),
        getWorkloadMetrics: () => ({ points: [{ value: 1.5 }] }),
      }),
    );

    // Act
    const streamed: string[] = [];
    for await (const e of w.getWorkloadLogs({ projectId: "p" })) streamed.push(e.message);
    const queried = await w.queryWorkloadLogs({ projectId: "p" });
    const points = await w.getWorkloadMetrics({ projectId: "p" });

    // Assert
    expect(streamed).toEqual(["x", "y"]);
    expect(queried[0]?.message).toBe("q");
    expect(points[0]?.value).toBe(1.5);
  });
});

describe("aiClient", () => {
  test("listAiCredentials unwraps, deleteAiCredential resolves to undefined, chat streams", async () => {
    // Arrange
    const a = aiClient(
      await serve(AiService, {
        listAiCredentials: () => ({ credentials: [{ aiCredentialId: "c" }] }),
        deleteAiCredential: () => ({}),
        async *chat() {
          yield {};
          yield {};
        },
      }),
    );

    // Act
    const creds = await a.listAiCredentials({});
    const out = await a.deleteAiCredential({ aiCredentialId: "c" });
    let events = 0;
    for await (const _ of a.chat({ projectId: "p" })) events++;

    // Assert
    expect(creds.map((c) => c.aiCredentialId)).toEqual(["c"]);
    expect(out).toBeUndefined();
    expect(events).toBe(2);
  });
});

describe("application waits", () => {
  test("waitApplication returns once nothing is rolling out, waitJob once the job is ready", async () => {
    // Arrange
    let appCalls = 0;
    let jobCalls = 0;
    const client = await serve(ApplicationService, {
      getApplication: () => ({
        status:
          ++appCalls < 2
            ? status(ResourcePhase.IN_PROGRESS, "Pending")
            : status(ResourcePhase.STOPPED, "NoActiveRelease"),
      }),
    });
    const jobClient = await serve(JobService, {
      getJob: () => ({
        status: ++jobCalls < 2 ? status(ResourcePhase.IN_PROGRESS, "Pending") : status(ResourcePhase.AVAILABLE),
      }),
    });
    const req = { projectId: "p", environmentId: "e" };

    // Act
    const app = await applicationClient(client).waitApplication({ ...req, applicationId: "a" }, { intervalMs: 1 });
    const job = await applicationClient(jobClient).waitJob({ ...req, jobId: "j" }, { intervalMs: 1 });

    // Assert
    expect(app.status?.phase).toBe(ResourcePhase.STOPPED);
    expect(job.status?.phase).toBe(ResourcePhase.AVAILABLE);
  });

  test("waitJob returns on a reason only the user can fix", async () => {
    const client = await serve(JobService, {
      getJob: () => ({ status: status(ResourcePhase.IN_PROGRESS, "ConfigNotFound") }),
    });

    const job = await applicationClient(client).waitJob(
      { projectId: "p", environmentId: "e", jobId: "j" },
      { intervalMs: 1 },
    );

    expect(job.status?.reason).toBe("ConfigNotFound");
  });
});
