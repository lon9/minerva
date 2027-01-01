import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import {
  ProjectDeletionEdgeKind,
  ProjectDeletionEdgeSchema,
  ProjectDeletionTaskCountsSchema,
  ProjectDeletionTaskSchema,
  ProjectDeletionTaskState,
  ProjectState,
} from "@minerva/api-client";
import { describe, expect, it } from "vitest";
import {
  DETAIL_POLL_INTERVAL_MS,
  formatGraceRemaining,
  hasFailedTask,
  pollIntervalFor,
  taskCountsTotal,
  taskStateStyle,
  toDeletionDag,
} from "./model";

const NOW = new Date("2026-09-29T00:00:00Z");

describe("taskStateStyle", () => {
  it.each([
    [ProjectDeletionTaskState.PENDING, "projectDeletions.taskState.pending"],
    [ProjectDeletionTaskState.IN_PROGRESS, "projectDeletions.taskState.inProgress"],
    [ProjectDeletionTaskState.DONE, "projectDeletions.taskState.done"],
    [ProjectDeletionTaskState.FAILED, "projectDeletions.taskState.failed"],
    [ProjectDeletionTaskState.SKIPPED, "projectDeletions.taskState.skipped"],
    [ProjectDeletionTaskState.UNSPECIFIED, "projectDeletions.taskState.unknown"],
  ])("names the label key of state %s as %s", (state, label) => {
    expect(taskStateStyle(state).labelKey).toBe(label);
  });

  it("gives FAILED a distinct emphasised tone so it stands out", () => {
    const tones = new Set(
      [
        ProjectDeletionTaskState.PENDING,
        ProjectDeletionTaskState.IN_PROGRESS,
        ProjectDeletionTaskState.DONE,
        ProjectDeletionTaskState.FAILED,
        ProjectDeletionTaskState.SKIPPED,
      ].map((state) => taskStateStyle(state).className),
    );
    expect(tones.size).toBe(5);
    expect(taskStateStyle(ProjectDeletionTaskState.FAILED).className).toContain("destructive");
  });
});

describe("formatGraceRemaining", () => {
  it("returns days and hours while more than a day remains", () => {
    const expires = timestampFromDate(new Date("2026-10-02T05:30:00Z"));
    expect(formatGraceRemaining(expires, NOW, "Expired")).toBe("3d 5h");
  });

  it("returns hours and minutes under a day", () => {
    const expires = timestampFromDate(new Date("2026-09-29T05:30:00Z"));
    expect(formatGraceRemaining(expires, NOW, "Expired")).toBe("5h 30m");
  });

  it("returns minutes only under an hour", () => {
    const expires = timestampFromDate(new Date("2026-09-29T00:12:00Z"));
    expect(formatGraceRemaining(expires, NOW, "Expired")).toBe("12m");
  });

  it("returns the expired label at or after the expiry time", () => {
    expect(formatGraceRemaining(timestampFromDate(NOW), NOW, "Expired")).toBe("Expired");
    expect(formatGraceRemaining(timestampFromDate(new Date("2026-09-01T00:00:00Z")), NOW, "Expired")).toBe("Expired");
  });

  it("returns an em dash when there is no expiry", () => {
    expect(formatGraceRemaining(undefined, NOW, "Expired")).toBe("—");
  });
});

describe("task counts", () => {
  const counts = create(ProjectDeletionTaskCountsSchema, { pending: 1, inProgress: 2, done: 3, failed: 4, skipped: 5 });

  it("hasFailedTask is true only when failed > 0", () => {
    expect(hasFailedTask(counts)).toBe(true);
    expect(hasFailedTask(create(ProjectDeletionTaskCountsSchema, { failed: 0, done: 2 }))).toBe(false);
    expect(hasFailedTask(undefined)).toBe(false);
  });

  it("taskCountsTotal sums every state", () => {
    expect(taskCountsTotal(counts)).toBe(15);
    expect(taskCountsTotal(undefined)).toBe(0);
  });
});

describe("pollIntervalFor", () => {
  it("polls every 5 seconds while DELETE_REQUESTED (it turns DELETING when the grace period ends) and DELETING", () => {
    expect(DETAIL_POLL_INTERVAL_MS).toBe(5000);
    expect(pollIntervalFor(ProjectState.DELETING)).toBe(5000);
    expect(pollIntervalFor(ProjectState.DELETE_REQUESTED)).toBe(5000);
  });

  it.each([ProjectState.DELETED, ProjectState.ACTIVE, undefined])("does not poll in state %s", (state) => {
    expect(pollIntervalFor(state)).toBe(false);
  });
});

describe("toDeletionDag", () => {
  const tasks = [
    create(ProjectDeletionTaskSchema, { serviceName: "iam", stage: 2, state: ProjectDeletionTaskState.PENDING }),
    create(ProjectDeletionTaskSchema, {
      serviceName: "application",
      stage: 0,
      state: ProjectDeletionTaskState.FAILED,
      attempts: 5,
      lastError: "boom",
    }),
    create(ProjectDeletionTaskSchema, {
      serviceName: "registry",
      stage: 1,
      state: ProjectDeletionTaskState.SKIPPED,
      skippedBy: "operator-1",
      skipReason: "purged by hand",
    }),
  ];
  const edges = [
    create(ProjectDeletionEdgeSchema, {
      fromService: "application",
      toService: "registry",
      kind: ProjectDeletionEdgeKind.HARD,
    }),
    create(ProjectDeletionEdgeSchema, {
      fromService: "registry",
      toService: "iam",
      kind: ProjectDeletionEdgeKind.SOFT,
    }),
  ];

  it("orders nodes by stage then name and carries task details", () => {
    const dag = toDeletionDag(tasks, edges);

    expect(dag.nodes.map((n) => n.id)).toEqual(["application", "registry", "iam"]);
    expect(dag.nodes[0]).toMatchObject({
      stage: 0,
      state: ProjectDeletionTaskState.FAILED,
      attempts: 5,
      lastError: "boom",
    });
    expect(dag.nodes[1]).toMatchObject({ skippedBy: "operator-1", skipReason: "purged by hand" });
  });

  it("draws a CLEANUP edge dashed like a SOFT one", () => {
    const dag = toDeletionDag(tasks, [
      create(ProjectDeletionEdgeSchema, {
        fromService: "registry",
        toService: "iam",
        kind: ProjectDeletionEdgeKind.CLEANUP,
      }),
    ]);

    expect(dag.edges).toEqual([{ id: "registry->iam", source: "registry", target: "iam", dashed: true }]);
  });

  it("draws edges dependent -> dependency, dashed for SOFT", () => {
    const dag = toDeletionDag(tasks, edges);

    expect(dag.edges).toEqual([
      { id: "application->registry", source: "application", target: "registry", dashed: false },
      { id: "registry->iam", source: "registry", target: "iam", dashed: true },
    ]);
  });

  it("drops edges whose endpoint is not a task", () => {
    const dag = toDeletionDag(tasks, [
      create(ProjectDeletionEdgeSchema, {
        fromService: "application",
        toService: "ghost",
        kind: ProjectDeletionEdgeKind.HARD,
      }),
    ]);

    expect(dag.edges).toEqual([]);
  });

  it("returns an empty DAG for no tasks", () => {
    expect(toDeletionDag([], [])).toEqual({ nodes: [], edges: [] });
  });
});
