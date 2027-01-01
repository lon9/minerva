import { render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useAuth } from "../context";
import { RequireAuth } from "./require-auth";

vi.mock("../context", () => ({
  useAuth: vi.fn(),
}));

function LoginStub() {
  const location = useLocation();
  const state = location.state as { from?: string } | null;
  return <div>Login page, from={state?.from ?? "none"}</div>;
}

function renderProtected(initialPath: string) {
  return render(
    <MemoryRouter initialEntries={[initialPath]}>
      <Routes>
        <Route path="/login" element={<LoginStub />} />
        <Route
          path="/iam/groups"
          element={
            <RequireAuth>
              <div>Groups Page</div>
            </RequireAuth>
          }
        />
      </Routes>
    </MemoryRouter>,
  );
}

describe("RequireAuth", () => {
  beforeEach(() => {
    vi.mocked(useAuth).mockReset();
  });

  it("redirects to /login with the current path in state when not authenticated", () => {
    vi.mocked(useAuth).mockReturnValue({ isAuthenticated: false } as any);

    renderProtected("/iam/groups");

    expect(screen.getByText("Login page, from=/iam/groups")).toBeTruthy();
    expect(screen.queryByText("Groups Page")).toBeNull();
  });

  it("renders the protected children when authenticated", () => {
    vi.mocked(useAuth).mockReturnValue({ isAuthenticated: true } as any);

    renderProtected("/iam/groups");

    expect(screen.getByText("Groups Page")).toBeTruthy();
  });

  it("preserves the query string in the redirect state", () => {
    vi.mocked(useAuth).mockReturnValue({ isAuthenticated: false } as any);

    renderProtected("/iam/groups?tab=members");

    expect(screen.getByText("Login page, from=/iam/groups?tab=members")).toBeTruthy();
  });
});
