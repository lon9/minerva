import { afterEach, describe, expect, test } from "vitest";
import { IamAdminService } from "../gen/paas/iam/v1/iam_admin_pb.js";
import { IamAuthzService } from "../gen/paas/iam/v1/iam_authz_pb.js";
import { iamClient } from "./iam.js";
import { serveForTest } from "./testserver.js";

const closers: (() => Promise<void>)[] = [];
afterEach(async () => {
  await Promise.all(closers.splice(0).map((c) => c()));
});

async function setupAdmin(impl: Parameters<typeof serveForTest<typeof IamAdminService>>[1]) {
  const { client, close } = await serveForTest(IamAdminService, impl);
  closers.push(close);
  return iamClient(client);
}

describe("iamClient", () => {
  test("listGroups follows pages and passes the project id", async () => {
    // Arrange
    const projects: string[] = [];
    const iam = await setupAdmin({
      listGroups(req) {
        projects.push(req.projectId);
        return req.pageToken
          ? { groups: [{ groupId: "g2" }], nextPageToken: "" }
          : { groups: [{ groupId: "g1" }], nextPageToken: "n" };
      },
    });

    // Act
    const ids: string[] = [];
    for await (const g of iam.listGroups({ projectId: "p" })) ids.push(g.groupId);

    // Assert
    expect(ids).toEqual(["g1", "g2"]);
    expect(projects).toEqual(["p", "p"]);
  });

  test("listWorkloadIdentityBindings and listPermissions unwrap the lists", async () => {
    // Arrange
    const iam = await setupAdmin({
      listWorkloadIdentityBindings: () => ({ bindings: [{ workloadIdentityBindingId: "b" }] }),
      listPermissions: () => ({ permissions: [{ permissionKey: "a.b" }, { permissionKey: "c.d" }] }),
    });

    // Act
    const bindings = await iam.listWorkloadIdentityBindings({ projectId: "p", serviceAccountId: "sa" });
    const perms = await iam.listPermissions();

    // Assert
    expect(bindings.map((b) => b.workloadIdentityBindingId)).toEqual(["b"]);
    expect(perms.map((p) => p.permissionKey)).toEqual(["a.b", "c.d"]);
  });

  test("void RPCs resolve to undefined and send the request", async () => {
    // Arrange
    const deleted: string[] = [];
    const iam = await setupAdmin({
      deleteGroup(req) {
        deleted.push(req.groupId);
        return {};
      },
    });

    // Act
    const out = await iam.deleteGroup({ groupId: "g" });

    // Assert
    expect(out).toBeUndefined();
    expect(deleted).toEqual(["g"]);
  });

  test("checkPermission opens allowed; checkPermissions returns the map; effective returns keys", async () => {
    // Arrange
    const { client, close } = await serveForTest(IamAuthzService, {
      checkPermission: () => ({ allowed: true }),
      checkPermissions: () => ({ allowed: { "a.b": true, "c.d": false } }),
      listEffectivePermissions: () => ({ permissionKeys: ["a.b"] }),
    });
    closers.push(close);
    const iam = iamClient(client);

    // Act
    const allowed = await iam.checkPermission({ projectId: "p", permissionKey: "a.b" });
    const map = await iam.checkPermissions({ projectId: "p", permissionKeys: ["a.b", "c.d"] });
    const keys = await iam.listEffectivePermissions({ projectId: "p" });

    // Assert
    expect(allowed).toBe(true);
    expect(map).toEqual({ "a.b": true, "c.d": false });
    expect(keys).toEqual(["a.b"]);
  });
});
