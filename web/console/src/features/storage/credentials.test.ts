import { type ApiClients, DataAccess } from "@minerva/api-client";
import { describe, expect, it, vi } from "vitest";
import { credentialFetcher } from "./credentials";

function clientsReturning(response: Record<string, unknown>) {
  const getStorageCredentials = vi.fn().mockResolvedValue(response);
  return { clients: { storageAdmin: { getStorageCredentials } } as unknown as ApiClients, getStorageCredentials };
}

const response = {
  accessKeyId: "AK",
  secretAccessKey: "SK",
  sessionToken: "ST",
  expireTime: { seconds: 1_790_000_000n, nanos: 0 },
  physicalBucket: "bkt-1",
  s3Endpoint: "https://s3.example.com",
};

describe("credentialFetcher", () => {
  it.each([
    ["read", DataAccess.READ],
    ["write", DataAccess.WRITE],
    ["delete", DataAccess.DELETE],
  ] as const)("requests exactly the %s access for the bucket", async (access, wire) => {
    const { clients, getStorageCredentials } = clientsReturning(response);

    await credentialFetcher(clients, "project-1", "assets")(access);

    expect(getStorageCredentials).toHaveBeenCalledWith({
      projectId: "project-1",
      bucketName: "assets",
      accesses: [wire],
    });
  });

  it("maps the response into credentials with a real expiration date", async () => {
    const { clients } = clientsReturning(response);

    const got = await credentialFetcher(clients, "project-1", "assets")("read");

    expect(got).toEqual({
      accessKeyId: "AK",
      secretAccessKey: "SK",
      sessionToken: "ST",
      expiration: new Date(1_790_000_000_000),
      physicalBucket: "bkt-1",
      endpoint: "https://s3.example.com",
    });
  });

  it("rejects a response with no expiration rather than caching credentials forever", async () => {
    const { clients } = clientsReturning({ ...response, expireTime: undefined });

    await expect(credentialFetcher(clients, "project-1", "assets")("read")).rejects.toThrow(/expiration/i);
  });
});
