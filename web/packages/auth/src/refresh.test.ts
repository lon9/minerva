import { beforeEach, describe, expect, it, type Mock, vi } from "vitest";
import { refreshAccessToken } from "./refresh";

describe("refreshAccessToken", () => {
  let fetchMock: Mock<typeof fetch>;

  beforeEach(() => {
    fetchMock = vi.fn();
    globalThis.fetch = fetchMock;
  });

  it("posts the refresh_token grant to Hydra's token endpoint", async () => {
    fetchMock.mockResolvedValue({
      ok: true,
      json: async () => ({
        access_token: "new-access-token",
        refresh_token: "new-refresh-token",
        id_token: "new-id-token",
        expires_in: 600,
      }),
    } as Response);

    await refreshAccessToken({
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      refreshToken: "old-refresh-token",
    });

    expect(fetchMock).toHaveBeenCalledWith("http://localhost:4444/oauth2/token", {
      method: "POST",
      headers: {
        "Content-Type": "application/x-www-form-urlencoded",
      },
      body: new URLSearchParams({
        grant_type: "refresh_token",
        refresh_token: "old-refresh-token",
        client_id: "web-console",
      }).toString(),
    });
  });

  it("returns the new tokens with a computed expiresAt", async () => {
    const now = Math.floor(Date.now() / 1000);
    fetchMock.mockResolvedValue({
      ok: true,
      json: async () => ({
        access_token: "new-access-token",
        refresh_token: "new-refresh-token",
        id_token: "new-id-token",
        expires_in: 600,
      }),
    } as Response);

    const result = await refreshAccessToken({
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      refreshToken: "old-refresh-token",
    });

    expect(result.accessToken).toBe("new-access-token");
    expect(result.refreshToken).toBe("new-refresh-token");
    expect(result.idToken).toBe("new-id-token");
    expect(result.expiresAt).toBeGreaterThanOrEqual(now + 600);
    expect(result.expiresAt).toBeLessThanOrEqual(now + 605);
  });

  it("throws when Hydra rejects the refresh token", async () => {
    fetchMock.mockResolvedValue({
      ok: false,
      status: 401,
      text: async () => "invalid_grant",
    } as Response);

    await expect(
      refreshAccessToken({
        hydraPublicUrl: "http://localhost:4444",
        clientId: "web-console",
        refreshToken: "revoked-refresh-token",
      }),
    ).rejects.toThrow(/401/);
  });
});
