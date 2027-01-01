import { beforeEach, describe, expect, it, type Mock, vi } from "vitest";
import { createTokenRefresher } from "./token-refresher";
import { InMemoryTokenStore } from "./token-store";

describe("createTokenRefresher", () => {
  let tokenStore: InMemoryTokenStore;
  let fetchMock: Mock<typeof fetch>;
  let assignMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    tokenStore = new InMemoryTokenStore();
    tokenStore.setTokens({
      accessToken: "old-access-token",
      refreshToken: "old-refresh-token",
      idToken: "old-id-token",
      expiresAt: 1,
    });

    fetchMock = vi.fn();
    globalThis.fetch = fetchMock;

    assignMock = vi.fn();
    Object.defineProperty(window, "location", {
      value: { assign: assignMock, pathname: "/projects/proj-1", search: "?tab=members" },
      writable: true,
    });

    sessionStorage.clear();
  });

  it("shares one refresh between concurrent callers, so a rotated token is never reused", async () => {
    fetchMock.mockResolvedValue({
      ok: true,
      json: async () => ({
        access_token: "new-access-token",
        refresh_token: "new-refresh-token",
        id_token: "new-id-token",
        expires_in: 600,
      }),
    } as Response);
    const refreshTokens = createTokenRefresher({
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      redirectUri: "https://console.example/auth/callback",
      tokenStore,
    });

    await Promise.all([refreshTokens(), refreshTokens()]);
    expect(fetchMock).toHaveBeenCalledTimes(1);

    await refreshTokens();
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it("persists the refreshed tokens into the token store on success", async () => {
    fetchMock.mockResolvedValue({
      ok: true,
      json: async () => ({
        access_token: "new-access-token",
        refresh_token: "new-refresh-token",
        id_token: "new-id-token",
        expires_in: 600,
      }),
    } as Response);

    const refreshTokens = createTokenRefresher({
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      redirectUri: "https://console.example/auth/callback",
      tokenStore,
    });

    const result = await refreshTokens();

    expect(result.accessToken).toBe("new-access-token");
    expect(tokenStore.getAccessToken()).toBe("new-access-token");
    expect(tokenStore.getRefreshToken()).toBe("new-refresh-token");
  });

  it("does not touch window.location when the refresh call succeeds", async () => {
    fetchMock.mockResolvedValue({
      ok: true,
      json: async () => ({
        access_token: "new-access-token",
        refresh_token: "new-refresh-token",
        id_token: "new-id-token",
        expires_in: 600,
      }),
    } as Response);

    const refreshTokens = createTokenRefresher({
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      redirectUri: "https://console.example/auth/callback",
      tokenStore,
    });

    await refreshTokens();

    expect(assignMock).not.toHaveBeenCalled();
  });

  it.each([
    [
      "Hydra is unavailable",
      () => Promise.resolve({ ok: false, status: 503, text: async () => "unavailable" } as Response),
    ],
    [
      "Hydra is rate limiting",
      () => Promise.resolve({ ok: false, status: 429, text: async () => "slow down" } as Response),
    ],
    ["the request does not reach Hydra", () => Promise.reject(new TypeError("Failed to fetch"))],
  ])("keeps the session and the page when %s", async (_, answer) => {
    // Arrange
    fetchMock.mockImplementation(answer);
    tokenStore.setTokens({ accessToken: "old", refreshToken: "r", idToken: "id", expiresAt: 0 });
    const refreshTokens = createTokenRefresher({
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      redirectUri: "https://console.example/auth/callback",
      tokenStore,
    });

    // Act & Assert: the caller's request fails; what was typed into the page stays.
    await expect(refreshTokens()).rejects.toThrow();
    expect(tokenStore.getRefreshToken()).toBe("r");
    expect(assignMock).not.toHaveBeenCalled();
  });

  it("clears the token store and redirects to Hydra login for the current path when Hydra rejects the refresh token", async () => {
    fetchMock.mockResolvedValue({
      ok: false,
      status: 401,
      text: async () => "invalid_grant",
    } as Response);

    const refreshTokens = createTokenRefresher({
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      redirectUri: "https://console.example/auth/callback",
      tokenStore,
    });

    await expect(refreshTokens()).rejects.toThrow();

    expect(tokenStore.getAccessToken()).toBeNull();
    expect(assignMock).toHaveBeenCalledOnce();
    const url = new URL(assignMock.mock.calls[0][0] as string);
    expect(url.origin).toBe("http://localhost:4444");
    expect(url.pathname).toBe("/oauth2/auth");
  });

  it("redirects to login without calling Hydra's token endpoint when there is no refresh token to use", async () => {
    tokenStore.clear();

    const refreshTokens = createTokenRefresher({
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      redirectUri: "https://console.example/auth/callback",
      tokenStore,
    });

    await expect(refreshTokens()).rejects.toThrow();

    expect(fetchMock).not.toHaveBeenCalled();
    expect(assignMock).toHaveBeenCalledOnce();
  });

  it("preserves the current path so the user returns to the page they were on after re-login", async () => {
    fetchMock.mockResolvedValue({
      ok: false,
      status: 401,
      text: async () => "invalid_grant",
    } as Response);

    const refreshTokens = createTokenRefresher({
      hydraPublicUrl: "http://localhost:4444",
      clientId: "web-console",
      redirectUri: "https://console.example/auth/callback",
      tokenStore,
    });

    await expect(refreshTokens()).rejects.toThrow();

    // handleLogin (design doc 5章) stashes the original path in
    // sessionStorage for the callback page to read after re-auth completes.
    expect(sessionStorage.getItem("auth_original_path")).toBe("/projects/proj-1?tab=members");
  });
});
