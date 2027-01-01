import { render, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { handleLogin } from "../login";
import { createLoginPage } from "./login-page";

vi.mock("../login", () => ({
  handleLogin: vi.fn(),
}));

const getAuthConfig = () => ({
  hydraPublicUrl: "http://localhost:4444",
  clientId: "web-console",
  redirectUri: "http://localhost:5173/auth/callback",
});

const LoginPage = createLoginPage({ getAuthConfig });

describe("LoginPage", () => {
  beforeEach(() => {
    vi.mocked(handleLogin).mockReset();
    vi.mocked(handleLogin).mockResolvedValue(undefined);
  });

  it("starts the Hydra login redirect with originalPath defaulting to / when no state is provided", async () => {
    render(
      <MemoryRouter initialEntries={["/login"]}>
        <LoginPage />
      </MemoryRouter>,
    );

    await waitFor(() => {
      expect(handleLogin).toHaveBeenCalledWith({
        hydraPublicUrl: "http://localhost:4444",
        clientId: "web-console",
        redirectUri: "http://localhost:5173/auth/callback",
        originalPath: "/",
      });
    });
  });

  it("uses location.state.from as originalPath when redirected here by a protected route", async () => {
    render(
      <MemoryRouter initialEntries={[{ pathname: "/login", state: { from: "/iam/groups" } }]}>
        <LoginPage />
      </MemoryRouter>,
    );

    await waitFor(() => {
      expect(handleLogin).toHaveBeenCalledWith(expect.objectContaining({ originalPath: "/iam/groups" }));
    });
  });

  it("shows an error message when starting the login redirect fails", async () => {
    vi.mocked(handleLogin).mockRejectedValueOnce(new Error("boom"));

    const { findByRole } = render(
      <MemoryRouter initialEntries={["/login"]}>
        <LoginPage />
      </MemoryRouter>,
    );

    const alert = await findByRole("alert");
    expect(alert.textContent).toContain("boom");
  });

  it("only calls handleLogin once even if the component re-renders", async () => {
    const { rerender } = render(
      <MemoryRouter initialEntries={["/login"]}>
        <LoginPage />
      </MemoryRouter>,
    );

    rerender(
      <MemoryRouter initialEntries={["/login"]}>
        <LoginPage />
      </MemoryRouter>,
    );

    await waitFor(() => {
      expect(handleLogin).toHaveBeenCalledTimes(1);
    });
  });
});
