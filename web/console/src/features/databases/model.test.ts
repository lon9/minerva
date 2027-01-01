import { type Database, DatabasePlan, ResourcePhase } from "@minerva/api-client";
import { describe, expect, it } from "vitest";
import {
  backupPhaseKey,
  buildUpdate,
  datetimeLocalToTimestampInit,
  endpointLabel,
  formatBytes,
  isInFlight,
  PLAN_OPTIONS,
  phaseKey,
  planLabel,
  planMaxStorageGb,
} from "./model";

function db(overrides: Partial<Database> = {}): Database {
  return {
    databaseId: "db-1",
    displayName: "main",
    version: "17",
    plan: DatabasePlan.SMALL,
    storageGb: 20,
    highAvailability: false,
    deletionProtection: true,
    suspended: false,
    extensions: [],
    status: { phase: ResourcePhase.AVAILABLE },
    ...overrides,
  } as Database;
}

describe("plan helpers", () => {
  it("offers the three plans smallest first with their storage caps", () => {
    expect(PLAN_OPTIONS.map((p) => [p.label, p.maxStorageGb])).toEqual([
      ["Nano", 10],
      ["Small", 100],
      ["Medium", 500],
    ]);
  });

  it("labels a plan and falls back to an empty string for an unknown one", () => {
    expect(planLabel(DatabasePlan.MEDIUM)).toBe("Medium");
    expect(planLabel(DatabasePlan.UNSPECIFIED)).toBe("");
    expect(planMaxStorageGb(DatabasePlan.NANO)).toBe(10);
    expect(planMaxStorageGb(DatabasePlan.UNSPECIFIED)).toBe(0);
  });
});

describe("status helpers", () => {
  it("maps every phase to its translation key", () => {
    expect(phaseKey(ResourcePhase.IN_PROGRESS, "Provisioning")).toBe("databases.phase.provisioning");
    expect(phaseKey(ResourcePhase.AVAILABLE)).toBe("databases.phase.ready");
    expect(phaseKey(ResourcePhase.IN_PROGRESS, "Updating")).toBe("databases.phase.updating");
    expect(phaseKey(ResourcePhase.STOPPED)).toBe("databases.phase.stopped");
    expect(phaseKey(ResourcePhase.FAILED)).toBe("databases.phase.failed");
    expect(phaseKey(ResourcePhase.DELETING)).toBe("databases.phase.deleting");
    expect(phaseKey(undefined)).toBe("databases.phase.pending");
  });

  it("treats provisioning, updating and deleting as still moving", () => {
    expect(isInFlight(db({ status: { phase: ResourcePhase.IN_PROGRESS } as Database["status"] }))).toBe(true);
    expect(isInFlight(db({ status: { phase: ResourcePhase.IN_PROGRESS } as Database["status"] }))).toBe(true);
    expect(isInFlight(db({ status: { phase: ResourcePhase.DELETING } as Database["status"] }))).toBe(true);
    expect(isInFlight(db())).toBe(false);
    expect(isInFlight(db({ status: { phase: ResourcePhase.STOPPED } as Database["status"] }))).toBe(false);
    expect(isInFlight(db({ status: { phase: ResourcePhase.FAILED } as Database["status"] }))).toBe(false);
  });

  it("maps backup phases to translation keys", () => {
    expect(backupPhaseKey({ phase: ResourcePhase.AVAILABLE, reason: "Completed", message: "" })).toBe(
      "databases.backups.phase.completed",
    );
    expect(backupPhaseKey({ phase: ResourcePhase.FAILED, reason: "Failed", message: "" })).toBe(
      "databases.backups.phase.failed",
    );
    expect(backupPhaseKey({ phase: ResourcePhase.UNSPECIFIED, reason: "", message: "" })).toBe("");
  });

  it("shows the endpoint as host:port and nothing before it exists", () => {
    expect(
      endpointLabel(
        db({
          status: { phase: ResourcePhase.AVAILABLE, endpoint: { host: "db-1-rw", port: 5432 } } as Database["status"],
        }),
      ),
    ).toBe("db-1-rw:5432");
    expect(endpointLabel(db())).toBe("");
  });
});

describe("buildUpdate", () => {
  const form = {
    displayName: "main",
    version: "17",
    plan: DatabasePlan.SMALL,
    storageGb: 20,
    highAvailability: false,
    deletionProtection: true,
    vector: false,
  };

  it("returns no paths when nothing changed", () => {
    expect(buildUpdate(db(), form).paths).toEqual([]);
  });

  it("names only the fields that changed, in a stable order", () => {
    const { resource, paths } = buildUpdate(db(), {
      ...form,
      storageGb: 50,
      highAvailability: true,
      deletionProtection: false,
    });

    expect(paths).toEqual(["storage_gb", "high_availability", "deletion_protection"]);
    expect(resource).toMatchObject({ storageGb: 50, highAvailability: true, deletionProtection: false });
  });

  it("covers the name, version and plan too", () => {
    const { paths } = buildUpdate(db(), { ...form, displayName: "renamed", version: "18", plan: DatabasePlan.MEDIUM });

    expect(paths).toEqual(["display_name", "version", "plan"]);
  });

  it("adds pgvector but never asks to remove it", () => {
    expect(buildUpdate(db(), { ...form, vector: true })).toEqual({
      resource: { extensions: ["vector"] },
      paths: ["extensions"],
    });
    expect(buildUpdate(db({ extensions: ["vector"] }), form).paths).toEqual([]);
  });
});

describe("datetimeLocalToTimestampInit", () => {
  it("leaves an empty value unset so the restore goes to the latest point", () => {
    expect(datetimeLocalToTimestampInit("")).toBeUndefined();
  });

  it("converts a local date-time to a protobuf timestamp", () => {
    const init = datetimeLocalToTimestampInit("2026-10-05T12:00");

    expect(Number(init?.seconds)).toBe(Math.floor(new Date("2026-10-05T12:00").getTime() / 1000));
  });

  it("rejects a value that is not a date", () => {
    expect(() => datetimeLocalToTimestampInit("soon")).toThrow(/date/i);
  });
});

describe("formatBytes", () => {
  it("renders binary units with one decimal above bytes", () => {
    expect(formatBytes(512n)).toBe("512 B");
    expect(formatBytes(1536n)).toBe("1.5 KiB");
    expect(formatBytes(5n * 1024n * 1024n)).toBe("5.0 MiB");
    expect(formatBytes(3n * 1024n * 1024n * 1024n)).toBe("3.0 GiB");
  });
});
