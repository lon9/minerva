import { getErrorMessage } from "@minerva/api-client";
import { render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { handleCallback } from "../callback";
import { useAuth } from "../context";
import { createCallbackPage } from "./callback-page";

vi.mock("../callback", () => ({
  handleCallback: vi.fn(),
}));

vi.mock("../context", () => ({
  useAuth: vi.fn(),
  tokenStore: { marker: "shared-token-store" },
}));

vi.mock("@minerva/api-client", () => ({
  getErrorMessage: vi.fn((error: unknown, fallback: string) => (error instanceof Error ? error.message : fallback)),
}));

const getAuthConfig = () => ({
  hydraPublicUrl: "http://localhost:4444",
  clientId: "web-console",
  redirectUri: "http://localhost:5173/auth/callback",
});

const CallbackPage = createCallbackPage({ getAuthConfig });

function renderAtCallback() {
  return render(
    <MemoryRouter initialEntries={["/auth/callback"]}>
      <Routes>
        <Route path="/auth/callback" element={<CallbackPage />} />
        <Route path="/iam/groups" element={<div>Groups Page</div>} />
        <Route path="/" element={<div>Home Page</div>} />
      </Routes>
    </MemoryRouter>,
  );
}

describe("CallbackPage", () => {
  let setCurrentUser: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    vi.mocked(handleCallback).mockReset();
    vi.mocked(getErrorMessage).mockClear();
    setCurrentUser = vi.fn();
    vi.mocked(useAuth).mockReturnValue({
      currentUser: null,
      isAuthenticated: false,
      setCurrentUser,
      getAccessToken: vi.fn(),
      getRefreshToken: vi.fn(),
      getIdToken: vi.fn(),
      setTokens: vi.fn(),
      clearAuth: vi.fn(),
    } as any);
  });

  it("sets the current user and navigates to the validated redirect path on success", async () => {
    vi.mocked(handleCallback).mockResolvedValueOnce({
      redirectPath: "/iam/groups",
      currentUser: { id: "user-123", email: "test@example.com" },
    });

    renderAtCallback();

    await waitFor(() => {
      expect(setCurrentUser).toHaveBeenCalledWith({ id: "user-123", email: "test@example.com" });
    });
    expect(await screen.findByText("Groups Page")).toBeTruthy();
  });

  it("passes the shared tokenStore singleton to handleCallback", async () => {
    vi.mocked(handleCallback).mockResolvedValueOnce({
      redirectPath: "/",
      currentUser: { id: "user-1", email: "a@example.com" },
    });

    renderAtCallback();

    await waitFor(() => {
      expect(handleCallback).toHaveBeenCalledWith(
        expect.objectContaining({ tokenStore: { marker: "shared-token-store" } }),
      );
    });
  });

  it("shows an error message and does not navigate when handleCallback fails", async () => {
    vi.mocked(handleCallback).mockRejectedValueOnce(new Error("State mismatch"));

    renderAtCallback();

    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("State mismatch");
    expect(setCurrentUser).not.toHaveBeenCalled();
    expect(screen.queryByText("Groups Page")).toBeNull();
  });

  it("only calls handleCallback once even if the component re-renders", async () => {
    vi.mocked(handleCallback).mockResolvedValueOnce({
      redirectPath: "/",
      currentUser: { id: "user-1", email: "a@example.com" },
    });

    const { rerender } = renderAtCallback();

    rerender(
      <MemoryRouter initialEntries={["/auth/callback"]}>
        <Routes>
          <Route path="/auth/callback" element={<CallbackPage />} />
          <Route path="/" element={<div>Home Page</div>} />
        </Routes>
      </MemoryRouter>,
    );

    await waitFor(() => {
      expect(handleCallback).toHaveBeenCalledTimes(1);
    });
  });
});
