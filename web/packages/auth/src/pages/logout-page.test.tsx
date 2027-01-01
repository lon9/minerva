import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useAuth } from "../context";
import { handleLogout } from "../logout";
import { createLogoutPage } from "./logout-page";

vi.mock("../logout", () => ({
  handleLogout: vi.fn(),
}));

vi.mock("../context", () => ({
  useAuth: vi.fn(),
  tokenStore: { marker: "shared-token-store" },
}));

const getAuthConfig = () => ({
  hydraPublicUrl: "http://localhost:4444",
  clientId: "web-console",
  redirectUri: "http://localhost:5173/auth/callback",
});

const LogoutPage = createLogoutPage({ getAuthConfig });

function renderLogoutPage(queryClient: QueryClient) {
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/logout"]}>
        <LogoutPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("LogoutPage", () => {
  let clearAuth: ReturnType<typeof vi.fn>;
  let queryClient: QueryClient;

  beforeEach(() => {
    vi.mocked(handleLogout).mockReset();
    vi.mocked(handleLogout).mockResolvedValue(undefined);
    clearAuth = vi.fn();
    vi.mocked(useAuth).mockReturnValue({
      currentUser: { id: "user-1", email: "a@example.com" },
      isAuthenticated: true,
      setCurrentUser: vi.fn(),
      getAccessToken: vi.fn(),
      getRefreshToken: vi.fn(),
      getIdToken: vi.fn(),
      setTokens: vi.fn(),
      clearAuth,
    } as any);
    queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  });

  it("calls handleLogout before clearing React auth state, so handleLogout can still read the id/refresh tokens", async () => {
    // handleLogout's own first synchronous steps read tokenStore's
    // idToken/refreshToken (needed for Hydra's revoke + RP-Initiated
    // Logout calls) before it clears the store itself. clearAuth() also
    // clears tokenStore (context.tsx) - calling it first would wipe those
    // tokens before handleLogout ever sees them, silently dropping
    // id_token_hint from the logout URL. A real Hydra container rejects
    // that outright once post_logout_redirect_uri is also set (confirmed
    // via web/e2e/tests/console-flow.spec.ts).
    const callOrder: string[] = [];
    clearAuth.mockImplementation(() => callOrder.push("clearAuth"));
    vi.mocked(handleLogout).mockImplementation(async () => {
      callOrder.push("handleLogout");
    });

    renderLogoutPage(queryClient);

    expect(callOrder).toEqual(["handleLogout", "clearAuth"]);
  });

  it("calls handleLogout with the shared tokenStore, query client, and this origin's /login as the post-logout redirect", () => {
    renderLogoutPage(queryClient);

    expect(handleLogout).toHaveBeenCalledWith({
      hydraPublicUrl: "http://localhost:4444",
      postLogoutRedirectUri: `${window.location.origin}/login`,
      tokenStore: { marker: "shared-token-store" },
      queryClient,
    });
  });

  it("only triggers logout once even if the component re-renders", () => {
    const { rerender } = renderLogoutPage(queryClient);

    rerender(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/logout"]}>
          <LogoutPage />
        </MemoryRouter>
      </QueryClientProvider>,
    );

    expect(handleLogout).toHaveBeenCalledTimes(1);
    expect(clearAuth).toHaveBeenCalledTimes(1);
  });
});
