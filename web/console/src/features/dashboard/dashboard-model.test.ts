import { ResourcePhase } from "@minerva/api-client";
import { describe, expect, it } from "vitest";
import { buildStatus, withDerivedStatus } from "../../test/status-fixtures";
import {
  addTallies,
  attentionItems,
  EMPTY_TALLY,
  onboardingSteps,
  problemBreakdown,
  recentFailedBuilds,
  tallyApplications,
  tallyDatabases,
  tallyFunctions,
} from "./dashboard-model";

const ready = [{ type: "Ready", status: "True", reason: "", message: "" }];
const notReady = [{ type: "Ready", status: "False", reason: "", message: "" }];
const degraded = [
  { type: "Ready", status: "False", reason: "BuildMissing", message: "" },
  { type: "Degraded", status: "True", reason: "BuildMissing", message: "no image" },
];

function app(overrides: Record<string, unknown> = {}) {
  return withDerivedStatus({ suspended: false, conditions: ready, activeReleaseRef: "", ...overrides }) as never;
}

function fn(overrides: Record<string, unknown> = {}) {
  return withDerivedStatus(
    { activeVersionRef: "v1", conditions: ready, ...overrides },
    { functionResource: true },
  ) as never;
}

function db(phase: DatabasePhase) {
  return { status: { phase } } as never;
}

function build(overrides: Record<string, unknown> = {}) {
  return {
    buildId: "b",
    environmentId: "e",
    status: buildStatus(4),
    createTime: { seconds: 100n },
    ...overrides,
  } as never;
}

describe("tallyApplications", () => {
  it("counts running, provisioning and suspended applications separately", () => {
    const tally = tallyApplications([
      app(),
      app({ conditions: notReady }),
      app({ suspended: true, conditions: notReady }),
    ]);

    expect(tally).toEqual({ total: 3, ready: 1, inProgress: 1, problem: 0, suspended: 1, notDeployed: 0 });
  });

  it("returns an all-zero tally for no applications", () => {
    expect(tallyApplications([])).toEqual(EMPTY_TALLY);
  });
});

describe("tallyFunctions", () => {
  it("maps a function without a version to not deployed and a not-ready one to a problem", () => {
    const tally = tallyFunctions([
      fn(),
      fn({ activeVersionRef: "" }),
      fn({ conditions: degraded }),
      fn({ conditions: [] }),
    ]);

    expect(tally).toEqual({ total: 4, ready: 1, inProgress: 1, problem: 1, suspended: 0, notDeployed: 1 });
  });
});

describe("tallyDatabases", () => {
  it("counts failed databases as problems and provisioning or updating ones as in progress", () => {
    const tally = tallyDatabases([
      db(ResourcePhase.AVAILABLE),
      db(ResourcePhase.IN_PROGRESS),
      db(ResourcePhase.IN_PROGRESS),
      db(ResourcePhase.FAILED),
      db(ResourcePhase.STOPPED),
    ]);

    expect(tally).toEqual({ total: 5, ready: 1, inProgress: 2, problem: 1, suspended: 1, notDeployed: 0 });
  });
});

describe("tallyDatabases of a Database being deleted", () => {
  it("counts it as in progress, not as stopped", () => {
    expect(tallyDatabases([db(ResourcePhase.DELETING)])).toMatchObject({ inProgress: 1, suspended: 0 });
  });
});

describe("addTallies", () => {
  it("sums every field", () => {
    const sum = addTallies(
      { total: 2, ready: 1, inProgress: 1, problem: 0, suspended: 0, notDeployed: 1 },
      { total: 3, ready: 1, inProgress: 0, problem: 1, suspended: 1, notDeployed: 0 },
    );

    expect(sum).toEqual({ total: 5, ready: 2, inProgress: 1, problem: 1, suspended: 1, notDeployed: 1 });
  });
});

describe("recentFailedBuilds", () => {
  it("keeps only failed builds, newest first, up to the limit", () => {
    const builds = [
      build({ buildId: "old", createTime: { seconds: 10n } }),
      build({ buildId: "ok", status: buildStatus(3), createTime: { seconds: 500n } }),
      build({ buildId: "new", createTime: { seconds: 300n } }),
      build({ buildId: "mid", createTime: { seconds: 200n } }),
    ];

    const failed = recentFailedBuilds(builds, 2);

    expect(failed.map((b) => b.buildId)).toEqual(["new", "mid"]);
  });

  it("does not mutate the input", () => {
    const builds = [
      build({ buildId: "a", createTime: { seconds: 1n } }),
      build({ buildId: "b", createTime: { seconds: 2n } }),
    ];

    recentFailedBuilds(builds, 5);

    expect(builds.map((b) => (b as { buildId: string }).buildId)).toEqual(["a", "b"]);
  });
});

describe("onboardingSteps", () => {
  it("marks nothing done for an empty project", () => {
    const steps = onboardingSteps({ environments: 0, applications: [], builds: 0 });

    expect(steps.map((s) => [s.id, s.done])).toEqual([
      ["environment", false],
      ["application", false],
      ["build", false],
      ["release", false],
    ]);
  });

  it("marks release done once an application has an active release", () => {
    const steps = onboardingSteps({
      environments: 1,
      applications: [app({ activeReleaseRef: "r1" })],
      builds: 1,
    });

    expect(steps.every((s) => s.done)).toBe(true);
  });

  it("keeps later steps open when an earlier one is missing", () => {
    const steps = onboardingSteps({ environments: 1, applications: [app()], builds: 0 });

    expect(steps.map((s) => s.done)).toEqual([true, true, false, false]);
  });
});

describe("attentionItems", () => {
  const ready = [{ type: "Ready", status: "True", reason: "", message: "" }];
  const failedApp = (id: string, env: string) =>
    withDerivedStatus({
      applicationId: id,
      displayName: `app-${id}`,
      environmentId: env,
      suspended: false,
      activeReleaseRef: "r1",
      conditions: [{ type: "Degraded", status: "True", reason: "CrashLoopBackOff", message: "exit 1" }],
    });

  it("lists failed Applications, not-ready Functions and failed Databases with a reason", () => {
    const items = attentionItems({
      applications: [
        failedApp("a1", "env-1"),
        withDerivedStatus({
          applicationId: "ok",
          displayName: "ok",
          environmentId: "env-1",
          suspended: false,
          activeReleaseRef: "r1",
          conditions: ready,
        }),
      ] as never,
      functions: [
        withDerivedStatus(
          {
            functionId: "f1",
            name: "fn",
            settings: { displayName: "Fn" },
            environmentId: "env-2",
            activeVersionRef: "v1",
            conditions: [
              { type: "Ready", status: "False", reason: "Crash", message: "boom" },
              { type: "Degraded", status: "True", reason: "Crash", message: "boom" },
            ],
          },
          { functionResource: true },
        ),
      ] as never,
      databases: [
        {
          databaseId: "d1",
          displayName: "db",
          environmentId: "env-1",
          status: { phase: ResourcePhase.FAILED, reason: "NoSpace", message: "full" },
        },
        { databaseId: "d2", displayName: "fine", environmentId: "env-1", status: { phase: ResourcePhase.AVAILABLE } },
      ] as never,
    });

    expect(items.map((i) => [i.kind, i.id, i.name, i.environmentId, i.reason])).toEqual([
      ["application", "a1", "app-a1", "env-1", "CrashLoopBackOff: exit 1"],
      ["function", "f1", "Fn", "env-2", "Crash: boom"],
      ["database", "d1", "db", "env-1", "NoSpace: full"],
    ]);
  });

  it("returns nothing when everything is healthy", () => {
    expect(attentionItems({ applications: [], functions: [], databases: [] })).toEqual([]);
  });
});

describe("problemBreakdown", () => {
  const item = (kind: "application" | "function" | "database", id: string, environmentId: string) => ({
    kind,
    id,
    name: id,
    environmentId,
    reason: "",
  });

  it("counts the problem resources of one kind per Environment, largest first", () => {
    const items = [
      item("application", "a1", "env-1"),
      item("application", "a2", "env-2"),
      item("application", "a3", "env-2"),
      item("function", "f1", "env-1"),
    ];

    expect(problemBreakdown(items, "application")).toEqual([
      { environmentId: "env-2", count: 2 },
      { environmentId: "env-1", count: 1 },
    ]);
    expect(problemBreakdown(items, "function")).toEqual([{ environmentId: "env-1", count: 1 }]);
    expect(problemBreakdown(items, "database")).toEqual([]);
  });
});
