import { Code, ConnectError } from "@connectrpc/connect";
import { type ApiClients, LogLevel, WorkloadKind, WorkloadMetric } from "@minerva/api-client";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { WorkloadLogs } from "./workload-logs";
import { WorkloadMetrics } from "./workload-metrics";

const SECONDS_PER_HOUR = 3600;

function logStream(entries: unknown[]): AsyncIterable<unknown> {
  return {
    async *[Symbol.asyncIterator]() {
      for (const entry of entries) {
        yield entry;
      }
    },
  };
}

const logEntry = (message: string, overrides: Record<string, unknown> = {}) => ({
  time: { seconds: 1_700_000_000n, nanos: 0 },
  pod: "web-abc-1",
  container: "app",
  message,
  ...overrides,
});

const point = (seconds: number, value: number) => ({ time: { seconds: BigInt(seconds), nanos: 0 }, value });

function createMockApiClients(
  overrides: Partial<Record<"getWorkloadLogs" | "getWorkloadMetrics", unknown>> = {},
): ApiClients {
  return {
    workloadObs: {
      getWorkloadLogs: vi.fn().mockImplementation(() => logStream([])),
      getWorkloadMetrics: vi.fn().mockResolvedValue({ points: [] }),
      ...overrides,
    } as any,
  } as unknown as ApiClients;
}

function renderPanel(apiClients: ApiClients, route = "/") {
  const props = {
    apiClients,
    projectId: "project-1",
    environmentId: "env-1",
    workloadKind: WorkloadKind.APPLICATION,
    workloadId: "app-1",
  };
  return renderFeature(
    <>
      <WorkloadMetrics {...props} />
      <WorkloadLogs {...props} />
    </>,
    { route },
  );
}

describe("workload logs", () => {
  it("shows a coloured line without its escape sequences", async () => {
    const getWorkloadLogs = vi.fn().mockImplementation(() => logStream([logEntry("\u001b[33mslow request\u001b[0m")]));

    renderPanel(createMockApiClients({ getWorkloadLogs }));

    const log = await screen.findByText(/slow request/);
    expect(log.textContent).not.toContain("[33m");
  });

  it("requests the logs of a Function when given the Function workload", async () => {
    const getWorkloadLogs = vi.fn().mockImplementation(() => logStream([logEntry("handler ready")]));
    const apiClients = createMockApiClients({ getWorkloadLogs });

    renderFeature(
      <WorkloadLogs
        apiClients={apiClients}
        projectId="project-1"
        environmentId="env-1"
        workloadKind={WorkloadKind.FUNCTION}
        workloadId="fn-1"
      />,
    );

    expect(await screen.findByText(/handler ready/)).toBeTruthy();
    expect(getWorkloadLogs.mock.calls[0][0]).toMatchObject({
      workloadKind: WorkloadKind.FUNCTION,
      workloadId: "fn-1",
    });
  });

  it("requests the logs of the application workload and lists the entries", async () => {
    const getWorkloadLogs = vi
      .fn()
      .mockImplementation(() => logStream([logEntry("listening on :8080"), logEntry("GET / 200")]));

    renderPanel(createMockApiClients({ getWorkloadLogs }));

    expect(await screen.findByText(/listening on :8080/)).toBeTruthy();
    expect(screen.getByText(/GET \/ 200/)).toBeTruthy();
    const request = getWorkloadLogs.mock.calls[0][0];
    expect(request).toMatchObject({
      projectId: "project-1",
      environmentId: "env-1",
      workloadKind: WorkloadKind.APPLICATION,
      workloadId: "app-1",
      follow: false,
    });
  });

  it("shows an empty state when the workload has no log lines", async () => {
    renderPanel(createMockApiClients());

    expect(await screen.findByText(/no log lines/i)).toBeTruthy();
  });

  it("shows the error message when fetching the logs fails", async () => {
    const getWorkloadLogs = vi.fn().mockImplementation(() => ({
      // biome-ignore lint/correctness/useYield: throws before yielding on purpose
      async *[Symbol.asyncIterator]() {
        throw new ConnectError("no permission", Code.PermissionDenied);
      },
    }));

    renderPanel(createMockApiClients({ getWorkloadLogs }));

    expect(await screen.findByText(/don't have permission/)).toBeTruthy();
  });

  it("sends the pod, container and contains filters when applied", async () => {
    const user = userEvent.setup();
    const getWorkloadLogs = vi.fn().mockImplementation(() => logStream([]));
    renderPanel(createMockApiClients({ getWorkloadLogs }));
    await screen.findByText(/no log lines/i);

    await user.type(screen.getByLabelText("Pod"), "web-abc-1");
    await user.type(screen.getByLabelText("Container"), "app");
    await user.type(screen.getByLabelText("Contains"), "error");
    await user.click(screen.getByRole("button", { name: "Apply filters" }));

    await waitFor(() =>
      expect(getWorkloadLogs).toHaveBeenLastCalledWith(
        expect.objectContaining({ pod: "web-abc-1", container: "app", contains: "error" }),
        expect.anything(),
      ),
    );
  });

  it("streams new lines when Follow is turned on", async () => {
    const user = userEvent.setup();
    const getWorkloadLogs = vi
      .fn()
      .mockImplementation((request: { follow: boolean }) => logStream(request.follow ? [logEntry("a live line")] : []));
    renderPanel(createMockApiClients({ getWorkloadLogs }));
    await screen.findByText(/no log lines/i);

    await user.click(screen.getByLabelText("Follow"));

    expect(await screen.findByText(/a live line/)).toBeTruthy();
    expect(getWorkloadLogs).toHaveBeenLastCalledWith(expect.objectContaining({ follow: true }), expect.anything());
  });
  it("asks for lines at or above the selected level and keeps it in the URL", async () => {
    const user = userEvent.setup();
    const getWorkloadLogs = vi.fn().mockImplementation(() => logStream([]));
    renderPanel(createMockApiClients({ getWorkloadLogs }));
    await waitFor(() => expect(getWorkloadLogs).toHaveBeenCalled());

    await user.click(screen.getByLabelText("Level"));
    await user.click(await screen.findByRole("option", { name: "Error" }));

    await waitFor(() => expect(getWorkloadLogs.mock.calls.at(-1)?.[0]).toMatchObject({ minLevel: LogLevel.ERROR }));
    expect(screen.getByTestId("location").textContent).toContain("logLevel=error");
  });

  it("restores the level from the URL and ignores one it does not know", async () => {
    const getWorkloadLogs = vi.fn().mockImplementation(() => logStream([]));
    const { unmount } = renderPanel(createMockApiClients({ getWorkloadLogs }), "/?logLevel=warn");
    await waitFor(() => expect(getWorkloadLogs).toHaveBeenCalled());
    expect(getWorkloadLogs.mock.calls[0][0]).toMatchObject({ minLevel: LogLevel.WARN });
    unmount();
    getWorkloadLogs.mockClear();

    renderPanel(createMockApiClients({ getWorkloadLogs }), "/?logLevel=loud");

    await waitFor(() => expect(getWorkloadLogs).toHaveBeenCalled());
    expect(getWorkloadLogs.mock.calls[0][0]).toMatchObject({ minLevel: LogLevel.UNSPECIFIED });
  });

  it("limits the logs to the selected time range and keeps it in the URL", async () => {
    const user = userEvent.setup();
    const getWorkloadLogs = vi.fn().mockImplementation(() => logStream([]));
    renderPanel(createMockApiClients({ getWorkloadLogs }));
    await screen.findByText(/no log lines/i);
    const nowSeconds = Math.floor(Date.now() / 1000);

    await user.click(screen.getByLabelText("Time range"));
    await user.click(await screen.findByRole("option", { name: "Last 6 hours" }));

    await waitFor(() => {
      const request = getWorkloadLogs.mock.calls.at(-1)?.[0];
      const startSeconds = Number(request.startTime.seconds);
      expect(Math.abs(nowSeconds - 6 * SECONDS_PER_HOUR - startSeconds)).toBeLessThan(30);
    });
    expect(screen.getByTestId("location").textContent).toContain("logRange=6h");
  });

  it("limits the logs to a custom start and end and keeps them in the URL", async () => {
    const user = userEvent.setup();
    const getWorkloadLogs = vi.fn().mockImplementation(() => logStream([]));
    renderPanel(createMockApiClients({ getWorkloadLogs }));
    await screen.findByText(/no log lines/i);

    await user.click(screen.getByLabelText("Time range"));
    await user.click(await screen.findByRole("option", { name: "Custom range" }));
    fireEvent.change(screen.getByLabelText("From"), { target: { value: "2026-11-01T10:00" } });
    fireEvent.change(screen.getByLabelText("To"), { target: { value: "2026-11-01T11:30" } });
    await user.click(screen.getByRole("button", { name: "Apply filters" }));

    await waitFor(() => {
      const request = getWorkloadLogs.mock.calls.at(-1)?.[0];
      expect(request.startTime).toBeDefined();
      expect(request.endTime).toBeDefined();
      expect(Number(request.endTime.seconds) - Number(request.startTime.seconds)).toBe(90 * 60);
    });
    expect(screen.getByTestId("location").textContent).toMatch(/logRange=custom.*logFrom=.*logTo=/);
  });

  it("restores a custom window from the URL and rejects an end before the start", async () => {
    const getWorkloadLogs = vi.fn().mockImplementation(() => logStream([]));
    renderPanel(
      createMockApiClients({ getWorkloadLogs }),
      "/?logRange=custom&logFrom=2026-11-01T11:00:00.000Z&logTo=2026-11-01T10:00:00.000Z",
    );

    expect(await screen.findByRole("alert")).toHaveProperty("textContent", expect.stringMatching(/end must be after/i));
    expect(getWorkloadLogs).not.toHaveBeenCalled();
  });

  it("restores the filters from the URL and suggests the Pods seen so far", async () => {
    const getWorkloadLogs = vi
      .fn()
      .mockImplementation(() =>
        logStream([logEntry("one", { pod: "web-abc-1" }), logEntry("two", { pod: "web-abc-2" })]),
      );
    renderPanel(createMockApiClients({ getWorkloadLogs }), "/?logPod=web-abc-2&logRange=15m");

    expect(await screen.findByText(/two/)).toBeTruthy();
    expect(getWorkloadLogs.mock.calls[0][0]).toEqual(expect.objectContaining({ pod: "web-abc-2" }));
    expect((screen.getByLabelText("Pod") as HTMLInputElement).value).toBe("web-abc-2");
    const options = Array.from(document.querySelectorAll("datalist option")).map((o) => o.getAttribute("value"));
    expect(options).toEqual(["web-abc-1", "web-abc-2"]);
  });

  it("downloads the lines on screen as a text file", async () => {
    const user = userEvent.setup();
    const getWorkloadLogs = vi.fn().mockImplementation(() => logStream([logEntry("line to keep")]));
    const createObjectURL = vi.fn().mockReturnValue("blob:logs");
    const revokeObjectURL = vi.fn();
    Object.assign(URL, { createObjectURL, revokeObjectURL });
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => undefined);
    renderPanel(createMockApiClients({ getWorkloadLogs }));
    await screen.findByText(/line to keep/);

    await user.click(screen.getByRole("button", { name: "Download" }));

    const blob = createObjectURL.mock.calls[0][0] as Blob;
    expect(await blob.text()).toContain("web-abc-1/app line to keep");
    expect(click).toHaveBeenCalled();
    click.mockRestore();
  });

  it("shows the empty state while following when no line matches", async () => {
    const user = userEvent.setup();
    const getWorkloadLogs = vi.fn().mockImplementation((request: { follow: boolean }) => ({
      async *[Symbol.asyncIterator]() {
        if (!request.follow) return;
        // A follow stream stays open without yielding when nothing matches.
        await new Promise<void>(() => undefined);
      },
    }));
    renderPanel(createMockApiClients({ getWorkloadLogs }));
    await screen.findByText(/no log lines/i);

    await user.click(screen.getByLabelText("Follow"));

    expect(await screen.findByText(/no log lines/i)).toBeTruthy();
  });

  it("holds new lines while paused and shows them on resume", async () => {
    const user = userEvent.setup();
    let push: (message: string) => void = () => undefined;
    const getWorkloadLogs = vi.fn().mockImplementation((request: { follow: boolean }) => ({
      async *[Symbol.asyncIterator]() {
        if (!request.follow) return;
        yield logEntry("first live line");
        const queue: unknown[] = [];
        let wake: () => void = () => undefined;
        push = (message) => {
          queue.push(logEntry(message));
          wake();
        };
        for (;;) {
          while (queue.length > 0) yield queue.shift();
          await new Promise<void>((resolve) => (wake = resolve));
        }
      },
    }));
    renderPanel(createMockApiClients({ getWorkloadLogs }));
    await screen.findByText(/no log lines/i);
    await user.click(screen.getByLabelText("Follow"));
    expect(await screen.findByText(/first live line/)).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "Pause" }));
    push("held line");
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.queryByText(/held line/)).toBeNull();

    await user.click(screen.getByRole("button", { name: "Resume" }));
    expect(await screen.findByText(/held line/)).toBeTruthy();
  });
});

describe("workload metrics", () => {
  it("requests the selected metric over the selected range", async () => {
    const user = userEvent.setup();
    const getWorkloadMetrics = vi.fn().mockResolvedValue({ points: [] });
    renderPanel(createMockApiClients({ getWorkloadMetrics }));

    await user.click(screen.getByRole("combobox", { name: "Metric" }));
    await user.click(await screen.findByRole("option", { name: "Latency p95" }));
    await user.click(screen.getByRole("combobox", { name: "Range" }));
    await user.click(await screen.findByRole("option", { name: "Last 6 hours" }));

    await waitFor(() => {
      const request = getWorkloadMetrics.mock.calls.at(-1)?.[0];
      expect(request).toMatchObject({
        projectId: "project-1",
        environmentId: "env-1",
        workloadKind: WorkloadKind.APPLICATION,
        workloadId: "app-1",
        metric: WorkloadMetric.LATENCY_P95,
      });
      const widthSeconds = Number(request.endTime.seconds - request.startTime.seconds);
      expect(widthSeconds).toBe(6 * SECONDS_PER_HOUR);
    });
  });

  it("draws the series and shows the latest value", async () => {
    const getWorkloadMetrics = vi.fn().mockResolvedValue({
      points: [point(1000, 1), point(1030, 2), point(1060, 4)],
    });
    renderPanel(createMockApiClients({ getWorkloadMetrics }));

    expect(await screen.findByRole("img", { name: /request rate/i })).toBeTruthy();
    expect(screen.getByText(/latest: 4/i)).toBeTruthy();
  });

  it("shows an empty state when the series has no points", async () => {
    renderPanel(createMockApiClients());

    expect(await screen.findByText(/no data in this range/i)).toBeTruthy();
  });

  it("shows the error message when fetching the metric fails", async () => {
    const getWorkloadMetrics = vi.fn().mockRejectedValue(new ConnectError("prometheus down", Code.Unavailable));
    renderPanel(createMockApiClients({ getWorkloadMetrics }));

    expect(await screen.findByText(/prometheus down/)).toBeTruthy();
  });
});
