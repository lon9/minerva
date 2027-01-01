import { useAuth } from "@minerva/auth";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { buildOperatorApiClients } from "../lib/operator-api-clients";
import { RequireOperator } from "./require-operator";

vi.mock("@minerva/auth", () => ({
  useAuth: vi.fn(),
}));

vi.mock("../lib/operator-api-clients", () => ({
  buildOperatorApiClients: vi.fn(),
}));

function renderGuarded(whoAmI: ReturnType<typeof vi.fn>) {
  vi.mocked(useAuth).mockReturnValue({} as any);
  vi.mocked(buildOperatorApiClients).mockReturnValue({
    iamAdmin: {} as any,
    projectAdmin: {} as any,
    iamPlatformAdmin: { whoAmI } as any,
    auditPlatform: {} as any,
  });

  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });

  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/"]}>
        <Routes>
          <Route path="/" element={<RequireOperator />}>
            <Route index element={<div>Protected Content</div>} />
          </Route>
          <Route path="/logout" element={<div>Logout Page</div>} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("RequireOperator", () => {
  beforeEach(() => {
    vi.mocked(useAuth).mockReset();
    vi.mocked(buildOperatorApiClients).mockReset();
  });

  it("renders the protected content when the caller is a registered Operator", async () => {
    const whoAmI = vi.fn().mockResolvedValue({ userId: "user-1", isOperator: true });
    renderGuarded(whoAmI);

    await waitFor(() => {
      expect(screen.getByText("Protected Content")).toBeTruthy();
    });
  });

  it("blocks a non-operator with no nav and no protected content", async () => {
    const whoAmI = vi.fn().mockResolvedValue({ userId: "user-1", isOperator: false });
    renderGuarded(whoAmI);

    await waitFor(() => {
      expect(screen.getByRole("alert")).toBeTruthy();
    });
    expect(screen.queryByText("Protected Content")).toBeNull();
  });

  it("offers a logout link to a non-operator so they can sign in as another user", async () => {
    const whoAmI = vi.fn().mockResolvedValue({ userId: "user-1", isOperator: false });
    renderGuarded(whoAmI);

    const link = await screen.findByRole("link", { name: "common.logout" });
    expect(link.getAttribute("href")).toBe("/logout");
  });

  it("blocks the caller when WhoAmI itself fails", async () => {
    const whoAmI = vi.fn().mockRejectedValue(new Error("network down"));
    renderGuarded(whoAmI);

    await waitFor(() => {
      expect(screen.getByRole("alert")).toBeTruthy();
    });
    expect(screen.queryByText("Protected Content")).toBeNull();
  });
});
