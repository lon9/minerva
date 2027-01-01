import { initializeI18n } from "@minerva/i18n";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { DashboardCard } from "./dashboard-card";

initializeI18n();

function renderCard(props: Partial<React.ComponentProps<typeof DashboardCard>> = {}) {
  return render(
    <MemoryRouter>
      <DashboardCard title="Pending" isPending={false} isError={false} onRetry={() => undefined} {...props}>
        <p>body</p>
      </DashboardCard>
    </MemoryRouter>,
  );
}

describe("DashboardCard", () => {
  it("shows the content once loaded", () => {
    renderCard();

    expect(screen.getByText("body")).toBeTruthy();
  });

  it("hides the content while pending", () => {
    renderCard({ isPending: true });

    expect(screen.queryByText("body")).toBeNull();
  });

  it("shows a retryable error instead of the content when loading failed", async () => {
    const onRetry = vi.fn();
    renderCard({ isError: true, onRetry });

    expect(screen.getByRole("alert")).toBeTruthy();
    expect(screen.queryByText("body")).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(onRetry).toHaveBeenCalledOnce();
  });

  it("links to the full view when a destination is given", () => {
    renderCard({ to: "/access-requests", toLabel: "View all" });

    expect(screen.getByRole("link", { name: "View all" }).getAttribute("href")).toBe("/access-requests");
  });
});
