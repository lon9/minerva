import { Code, ConnectError } from "@connectrpc/connect";
import { type ApiClients, Granularity, GroupBy } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { UsagePage } from "./usage-page";

const DAY_SECONDS = 86400;
const TODAY = Math.floor(Date.now() / 1000 / DAY_SECONDS) * DAY_SECONDS;

function point(startSeconds: number, quantity: string | undefined, complete = true) {
  return { startTime: { seconds: BigInt(startSeconds) }, quantity, complete };
}

function usageResponse(incompletePeriods = 0) {
  return {
    incompletePeriods,
    series: [
      { meter: "compute_cpu", service: "application", unit: "core_seconds", points: [point(TODAY, "7200")] },
      { meter: "compute_cpu", service: "function", unit: "core_seconds", points: [point(TODAY, "3600")] },
      { meter: "build", service: "build", unit: "seconds", points: [point(TODAY - DAY_SECONDS, undefined, false)] },
    ],
  };
}

function createMockApiClients(getProjectUsage = vi.fn().mockResolvedValue(usageResponse())): ApiClients {
  return {
    metering: { getProjectUsage },
    pubsub: { getLimits: vi.fn().mockResolvedValue({ limits: [{ resource: "topics", used: 4, limit: 20 }] }) },
    routing: { getLimits: vi.fn().mockRejectedValue(new Error("routing is not enabled")) },
    storageAdmin: { getLimits: vi.fn().mockResolvedValue({ limits: [{ resource: "buckets", used: 1, limit: 50 }] }) },
  } as unknown as ApiClients;
}

function renderPage(apiClients: ApiClients, route = "/usage") {
  return renderFeature(
    <CurrentProjectProvider projectId="project-123">
      <UsagePage apiClients={apiClients} />
    </CurrentProjectProvider>,
    { route },
  );
}

describe("UsagePage", () => {
  it("requests the last 7 days daily, split by service, for the selected project", async () => {
    const apiClients = createMockApiClients();
    renderPage(apiClients);

    await waitFor(() => expect(apiClients.metering.getProjectUsage).toHaveBeenCalledTimes(1));
    const req = vi.mocked(apiClients.metering.getProjectUsage).mock.calls[0][0] as {
      projectId: string;
      granularity: Granularity;
      groupBy: GroupBy;
      startTime: { seconds: bigint };
      endTime: { seconds: bigint };
    };
    expect(req.projectId).toBe("project-123");
    expect(req.granularity).toBe(Granularity.DAY);
    expect(req.groupBy).toBe(GroupBy.SERVICE);
    expect(Number(req.endTime.seconds) - Number(req.startTime.seconds)).toBe(7 * DAY_SECONDS);
  });

  it("draws one chart per meter and lists the services in a legend", async () => {
    renderPage(createMockApiClients());

    expect(await screen.findByRole("img", { name: /CPU/ })).toBeTruthy();
    expect(screen.getByRole("img", { name: /build/i })).toBeTruthy();
    const legend = screen.getByRole("list", { name: /services/i });
    expect(within(legend).getByText("application")).toBeTruthy();
    expect(within(legend).getByText("function")).toBeTruthy();
  });

  it("shows converted totals per meter and service in a table", async () => {
    renderPage(createMockApiClients());

    const table = await screen.findByRole("table", { name: /CPU/ });
    expect(within(table).getByText("2 core-hours")).toBeTruthy();
    expect(within(table).getByText("1 core-hours")).toBeTruthy();
  });

  it("explains that quantities are allocation integrals, not actual use", async () => {
    renderPage(createMockApiClients());

    expect(await screen.findByText(/what was allocated/i)).toBeTruthy();
    expect(screen.getByText(/not what was actually used/i)).toBeTruthy();
  });

  it("notes periods with missing data only when the server reports some", async () => {
    const { unmount } = renderPage(createMockApiClients(vi.fn().mockResolvedValue(usageResponse(2))));
    expect(await screen.findByText(/2 periods are missing data/i)).toBeTruthy();
    unmount();

    renderPage(createMockApiClients());
    await screen.findByRole("img", { name: /CPU/ });
    expect(screen.queryByText(/missing data/i)).toBeNull();
  });

  it("refetches with monthly granularity when the range changes to 12 months, and keeps it in the URL", async () => {
    const user = userEvent.setup();
    const apiClients = createMockApiClients();
    renderPage(apiClients);
    await screen.findByRole("img", { name: /CPU/ });

    await user.click(screen.getByRole("combobox", { name: "Range" }));
    await user.click(await screen.findByRole("option", { name: "Last 12 months (monthly)" }));

    await waitFor(() => expect(apiClients.metering.getProjectUsage).toHaveBeenCalledTimes(2));
    const req = vi.mocked(apiClients.metering.getProjectUsage).mock.calls[1][0] as { granularity: Granularity };
    expect(req.granularity).toBe(Granularity.MONTH);
    expect(screen.getByTestId("location").textContent).toContain("range=12m");
  });

  it("restores the range from a shared URL", async () => {
    const apiClients = createMockApiClients();

    renderPage(apiClients, "/usage?range=30d");

    await waitFor(() => expect(apiClients.metering.getProjectUsage).toHaveBeenCalledTimes(1));
    const req = vi.mocked(apiClients.metering.getProjectUsage).mock.calls[0][0] as {
      startTime: { seconds: bigint };
      endTime: { seconds: bigint };
    };
    expect(Number(req.endTime.seconds) - Number(req.startTime.seconds)).toBe(30 * DAY_SECONDS);
  });

  it("falls back to the default range for an unknown value in the URL", async () => {
    const apiClients = createMockApiClients();

    renderPage(apiClients, "/usage?range=bogus");

    await waitFor(() => expect(apiClients.metering.getProjectUsage).toHaveBeenCalledTimes(1));
    const req = vi.mocked(apiClients.metering.getProjectUsage).mock.calls[0][0] as {
      startTime: { seconds: bigint };
      endTime: { seconds: bigint };
    };
    expect(Number(req.endTime.seconds) - Number(req.startTime.seconds)).toBe(7 * DAY_SECONDS);
  });

  it("says so when nothing was recorded in the range", async () => {
    renderPage(createMockApiClients(vi.fn().mockResolvedValue({ series: [], incompletePeriods: 0 })));

    expect(await screen.findByText(/no usage recorded/i)).toBeTruthy();
  });

  it("shows a retryable error when the request fails", async () => {
    const getProjectUsage = vi.fn().mockRejectedValue(new ConnectError("down", Code.Unavailable));
    renderPage(createMockApiClients(getProjectUsage));

    expect(await screen.findByText("Could not load usage")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  it("shows how much of each Project limit is used, leaving out a service that cannot report one", async () => {
    renderPage(createMockApiClients());

    const limits = await screen.findByRole("region", { name: "Project limits" });

    expect(await within(limits).findByText("4 / 20")).toBeTruthy();
    expect(within(limits).getByText("1 / 50")).toBeTruthy();
    expect(within(limits).queryByText("Custom domains")).toBeNull();
  });
});
