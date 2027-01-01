import { WorkspaceNetwork } from "@minerva/api-client";
import { describe, expect, it } from "vitest";
import { buildCreateWorkspaceRequest, emptyWorkspaceForm, parsePorts, type WorkspaceForm } from "./workspace-model";

const scope = { projectId: "project-1", environmentId: "env-1" };
const valid: WorkspaceForm = {
  ...emptyWorkspaceForm,
  name: "try",
  image: "docker.io/library/debian:trixie-slim",
};

describe("parsePorts", () => {
  it("reads comma separated ports", () => {
    expect(parsePorts("5432, 6432")).toEqual([5432, 6432]);
  });

  it.each(["", " ", "0", "65536", "80,abc", "80,,81", "1,2,3,4,5", "80.5", "80,80"])("rejects %j", (text) => {
    expect(parsePorts(text)).toBeNull();
  });
});

describe("buildCreateWorkspaceRequest", () => {
  it("opens nothing by default", () => {
    const result = buildCreateWorkspaceRequest(scope, valid);

    expect(result).toEqual({
      ok: true,
      request: {
        ...scope,
        name: "try",
        displayName: "try",
        image: valid.image,
        network: WorkspaceNetwork.NONE,
        ttlSeconds: 3600,
        applicationAccess: [],
      },
    });
  });

  it("sends the chosen Applications with their ports, and the internet when asked", () => {
    const result = buildCreateWorkspaceRequest(scope, {
      ...valid,
      internet: true,
      ttlMinutes: "90",
      applicationAccess: { postgres: "5432", redis: "6379, 6380" },
    });

    expect(result).toMatchObject({
      ok: true,
      request: {
        network: WorkspaceNetwork.INTERNET,
        ttlSeconds: 5400,
        applicationAccess: [
          { application: "postgres", ports: [5432] },
          { application: "redis", ports: [6379, 6380] },
        ],
      },
    });
  });

  it.each([
    ["name", { name: "Bad_Name" }],
    ["name", { name: "" }],
    ["image", { image: " " }],
    ["ttl", { ttlMinutes: "0" }],
    ["ttl", { ttlMinutes: "1441" }],
    ["ttl", { ttlMinutes: "1.5" }],
    ["ports", { applicationAccess: { postgres: "" } }],
    ["ports", { applicationAccess: { postgres: "70000" } }],
    ["applications", { applicationAccess: { a: "1", b: "1", c: "1", d: "1", e: "1" } }],
  ] as const)("rejects an invalid %s", (field, patch) => {
    const result = buildCreateWorkspaceRequest(scope, { ...valid, ...patch });

    expect(result).toEqual({ ok: false, field });
  });
});
