import { QueryClient } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, type Mock, vi } from "vitest";
import { handleLogout } from "./logout";
import { InMemoryTokenStore } from "./token-store";

describe("handleLogout", () => {
  let tokenStore: InMemoryTokenStore;
  let queryClient: QueryClient;
  let fetchMock: Mock<typeof fetch>;
  let assignMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    tokenStore = new InMemoryTokenStore();
    queryClient = new QueryClient();

    // Set up tokens
    tokenStore.setTokens({
      accessToken: "access-token-123",
      refreshToken: "refresh-token-456",
      idToken: "id-token-789",
      expiresAt: 9999999999,
    });

    fetchMock = vi.fn();
    globalThis.fetch = fetchMock;

    assignMock = vi.fn();
    Object.defineProperty(window, "location", {
      value: { assign: assignMock },
      writable: true,
    });
  });

  it("clears tokens from memory", async () => {
    const options = {
      hydraPublicUrl: "http://localhost:4444",
      postLogoutRedirectUri: "https://console.example/login",
      tokenStore,
      queryClient,
    };

    fetchMock.mockResolvedValue({
      ok: true,
      text: async () => "",
    } as Response);

    await handleLogout(options);

    expect(tokenStore.getAccessToken()).toBeNull();
    expect(tokenStore.getRefreshToken()).toBeNull();
    expect(tokenStore.getIdToken()).toBeNull();
  });

  it("clears TanStack Query cache", async () => {
    const options = {
      hydraPublicUrl: "http://localhost:4444",
      postLogoutRedirectUri: "https://console.example/login",
      tokenStore,
      queryClient,
    };

    fetchMock.mockResolvedValue({
      ok: true,
      text: async () => "",
    } as Response);

    await handleLogout(options);

    expect(queryClient.getQueryCache().getAll()).toHaveLength(0);
  });

  it("calls Hydra revocation endpoint with refresh token", async () => {
    const options = {
      hydraPublicUrl: "http://localhost:4444",
      postLogoutRedirectUri: "https://console.example/login",
      tokenStore,
      queryClient,
    };

    fetchMock.mockResolvedValue({
      ok: true,
      text: async () => "",
    } as Response);

    await handleLogout(options);

    expect(fetchMock).toHaveBeenCalledWith("http://localhost:4444/oauth2/revoke", {
      method: "POST",
      headers: {
        "Content-Type": "application/x-www-form-urlencoded",
      },
      body: expect.stringContaining("token=refresh-token-456"),
    });
  });

  it("redirects to Hydra RP-Initiated Logout with id_token_hint", async () => {
    const options = {
      hydraPublicUrl: "http://localhost:4444",
      postLogoutRedirectUri: "https://console.example/login",
      tokenStore,
      queryClient,
    };

    fetchMock.mockResolvedValue({
      ok: true,
      text: async () => "",
    } as Response);

    await handleLogout(options);

    expect(assignMock).toHaveBeenCalledOnce();
    const url = assignMock.mock.calls[0][0] as string;

    expect(url).toContain("http://localhost:4444/oauth2/sessions/logout");
    expect(url).toContain("id_token_hint=id-token-789");
  });

  it("includes post_logout_redirect_uri, without which Hydra falls back to its own logout page instead of returning to the app", async () => {
    // Confirmed against a real Hydra container (web/e2e/tests/console-flow.spec.ts):
    // omitting post_logout_redirect_uri lands the browser on Hydra's own
    // "/oauth2/fallbacks/logout/callback" page instead of coming back to
    // the app.
    const options = {
      hydraPublicUrl: "http://localhost:4444",
      postLogoutRedirectUri: "https://console.example/login",
      tokenStore,
      queryClient,
    };

    fetchMock.mockResolvedValue({
      ok: true,
      text: async () => "",
    } as Response);

    await handleLogout(options);

    const url = new URL(assignMock.mock.calls[0][0] as string);
    expect(url.searchParams.get("post_logout_redirect_uri")).toBe("https://console.example/login");
  });

  it("handles revocation failure gracefully", async () => {
    const options = {
      hydraPublicUrl: "http://localhost:4444",
      postLogoutRedirectUri: "https://console.example/login",
      tokenStore,
      queryClient,
    };

    fetchMock.mockResolvedValue({
      ok: false,
      status: 400,
      text: async () => "Invalid token",
    } as Response);

    // Should not throw, should continue to logout navigation
    await expect(handleLogout(options)).resolves.not.toThrow();
    expect(assignMock).toHaveBeenCalledOnce();
  });

  it("handles network error during revocation", async () => {
    const options = {
      hydraPublicUrl: "http://localhost:4444",
      postLogoutRedirectUri: "https://console.example/login",
      tokenStore,
      queryClient,
    };

    fetchMock.mockRejectedValue(new Error("Network error"));

    // Should not throw, should continue to logout navigation
    await expect(handleLogout(options)).resolves.not.toThrow();
    expect(assignMock).toHaveBeenCalledOnce();
  });
});
