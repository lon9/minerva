import { describe, expect, it } from "vitest";
import { notificationTarget } from "./notification-target";

const base = { projectId: "p-1", org: "acme-o1" };
const prefix = "/o/acme-o1/p/p-1/e/e-1";

describe("notificationTarget", () => {
  it("links a rollout event to its Application", () => {
    const target = notificationTarget({
      ...base,
      payload: '{"application_id":"app-abcdefghij","release_id":"rel-abcdefghij","environment_id":"e-1"}',
    });

    expect(target).toEqual({
      kind: "application",
      id: "app-abcdefghij",
      path: `${prefix}/applications/app-abcdefghij`,
    });
  });

  it("links a Build event to the Builds screen of its Environment", () => {
    const target = notificationTarget({ ...base, payload: '{"build_id":"bld-abcdefghij","environment_id":"e-1"}' });

    expect(target).toEqual({ kind: "build", id: "bld-abcdefghij", path: `${prefix}/builds` });
  });

  it("links Function and Database events to their detail screens", () => {
    const fn = notificationTarget({ ...base, payload: '{"function_id":"fn-abcdefghij","environment_id":"e-1"}' });
    const db = notificationTarget({ ...base, payload: '{"database_id":"db-abcdefghij","environment_id":"e-1"}' });

    expect(fn?.path).toBe(`${prefix}/functions/fn-abcdefghij`);
    expect(db?.path).toBe(`${prefix}/databases/db-abcdefghij`);
  });

  it("carries the name the sender gave", () => {
    const target = notificationTarget({
      payload: JSON.stringify({ application_id: "app-1", name: "shop-api", environment_id: "env-1" }),
      projectId: "proj-1",
      org: "org-1",
    });

    expect(target?.name).toBe("shop-api");
  });

  it("returns null when the link cannot be built", () => {
    expect(notificationTarget({ ...base, payload: '{"build_id":"bld-abcdefghij"}' })).toBeNull(); // no Environment
    expect(notificationTarget({ ...base, payload: "not json" })).toBeNull();
    expect(notificationTarget({ ...base, payload: "{}" })).toBeNull();
    expect(
      notificationTarget({ ...base, projectId: "", payload: '{"build_id":"b","environment_id":"e-1"}' }),
    ).toBeNull();
    expect(
      notificationTarget({ ...base, org: undefined, payload: '{"build_id":"b","environment_id":"e-1"}' }),
    ).toBeNull();
  });
});
