import { type Destination, DestinationChannel, DestinationScope, Severity } from "@minerva/api-client";
import { initializeI18n } from "@minerva/i18n";
import { ToastProvider } from "@minerva/ui";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { type DestinationsApi, NotificationDestinations } from "./notification-destinations";

initializeI18n();

function destination(overrides: Partial<Destination> = {}): Destination {
  return {
    destinationId: "dst-1",
    scope: DestinationScope.PLATFORM,
    channel: DestinationChannel.SLACK,
    name: "ops-alerts",
    webhookHost: "hooks.slack.com",
    webhookFingerprint: "a1b2c3",
    eventTypePrefixes: [],
    disabledReason: "",
    minSeverity: Severity.WARNING,
    enabled: true,
    ...overrides,
  } as Destination;
}

function makeApi(destinations: Destination[], overrides: Partial<DestinationsApi> = {}): DestinationsApi {
  return {
    list: vi.fn().mockResolvedValue(destinations),
    create: vi.fn().mockResolvedValue(undefined),
    setEnabled: vi.fn().mockResolvedValue(undefined),
    replaceWebhookUrl: vi.fn().mockResolvedValue(undefined),
    remove: vi.fn().mockResolvedValue(undefined),
    test: vi.fn().mockResolvedValue({ delivered: true, httpStatus: 200 }),
    ...overrides,
  };
}

function renderPanel(api: DestinationsApi) {
  return render(
    <ToastProvider closeLabel="Close notification">
      <NotificationDestinations api={api} />
    </ToastProvider>,
  );
}

describe("NotificationDestinations", () => {
  it("lists a destination by host and fingerprint and never shows the webhook URL", async () => {
    renderPanel(makeApi([destination()]));

    const row = (await screen.findByText("ops-alerts")).closest("tr") as HTMLElement;
    expect(within(row).getByText(/hooks\.slack\.com/)).toBeTruthy();
    expect(within(row).getByText(/a1b2c3/)).toBeTruthy();
    expect(row.textContent).not.toMatch(/https?:\/\//);
  });

  it("shows why a destination was disabled", async () => {
    renderPanel(makeApi([destination({ enabled: false, disabledReason: "5 consecutive delivery failures" })]));

    expect(await screen.findByText(/5 consecutive delivery failures/)).toBeTruthy();
  });

  it("shows the empty state when nothing is registered", async () => {
    renderPanel(makeApi([]));

    expect(await screen.findByText(/nothing is registered/i)).toBeTruthy();
  });

  it("requires a name and a webhook URL, then creates the destination with the chosen filters", async () => {
    const api = makeApi([]);
    const user = userEvent.setup();
    renderPanel(api);

    await user.click(await screen.findByRole("button", { name: /add destination/i }));
    const submit = screen.getByRole("button", { name: /^create$/i }) as HTMLButtonElement;
    expect(submit.disabled).toBe(true);

    await user.click(screen.getByRole("radio", { name: "Discord" }));
    await user.type(screen.getByLabelText(/^name/i), "team-channel");
    await user.type(screen.getByLabelText(/webhook url/i), "https://discord.com/api/webhooks/1/abc");
    await user.type(screen.getByLabelText(/event type prefixes/i), "database., build.");
    await user.click(screen.getByRole("radio", { name: "Error" }));
    await user.click(submit);

    await waitFor(() =>
      expect(api.create).toHaveBeenCalledWith({
        channel: DestinationChannel.DISCORD,
        name: "team-channel",
        webhookUrl: "https://discord.com/api/webhooks/1/abc",
        eventTypePrefixes: ["database.", "build."],
        minSeverity: Severity.ERROR,
      }),
    );
  });

  it("sends a test and reports whether the destination accepted it", async () => {
    const api = makeApi([destination()], { test: vi.fn().mockResolvedValue({ delivered: false, httpStatus: 404 }) });
    const user = userEvent.setup();
    renderPanel(api);

    await user.click(await screen.findByRole("button", { name: /send test/i }));

    await waitFor(() => expect(api.test).toHaveBeenCalledWith("dst-1"));
    expect(await screen.findByText(/404/)).toBeTruthy();
  });

  it("disables and re-enables a destination", async () => {
    const api = makeApi([destination()]);
    const user = userEvent.setup();
    renderPanel(api);

    await user.click(await screen.findByRole("switch", { name: /ops-alerts/i }));

    await waitFor(() =>
      expect(api.setEnabled).toHaveBeenCalledWith(expect.objectContaining({ destinationId: "dst-1" }), false),
    );
  });

  it("replaces the webhook URL", async () => {
    const api = makeApi([destination()]);
    const user = userEvent.setup();
    renderPanel(api);

    await user.click(await screen.findByRole("button", { name: /replace url/i }));
    await user.type(screen.getByLabelText(/new webhook url/i), "https://hooks.slack.com/services/T/B/new");
    await user.click(screen.getByRole("button", { name: /^replace$/i }));

    await waitFor(() =>
      expect(api.replaceWebhookUrl).toHaveBeenCalledWith(
        expect.objectContaining({ destinationId: "dst-1" }),
        "https://hooks.slack.com/services/T/B/new",
      ),
    );
  });

  it("asks for confirmation before deleting", async () => {
    const api = makeApi([destination()]);
    const user = userEvent.setup();
    renderPanel(api);

    await user.click(await screen.findByRole("button", { name: /^delete/i }));
    expect(api.remove).not.toHaveBeenCalled();
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: /^delete$/i }));

    await waitFor(() => expect(api.remove).toHaveBeenCalledWith("dst-1"));
  });

  it("offers Retry when the list cannot be loaded", async () => {
    const list = vi.fn().mockRejectedValueOnce(new Error("down")).mockResolvedValue([destination()]);
    const user = userEvent.setup();
    renderPanel(makeApi([], { list }));

    await user.click(await screen.findByRole("button", { name: /retry/i }));

    expect(await screen.findByText("ops-alerts")).toBeTruthy();
  });

  it("does not refetch when the parent hands it a new but equivalent api object", async () => {
    const list = vi.fn().mockResolvedValue([destination()]);
    const view = renderPanel(makeApi([], { list }));
    await screen.findByText("ops-alerts");

    view.rerender(
      <ToastProvider closeLabel="Close notification">
        <NotificationDestinations api={makeApi([], { list })} />
      </ToastProvider>,
    );

    expect(await screen.findByText("ops-alerts")).toBeTruthy();
    expect(list).toHaveBeenCalledTimes(1);
  });
});
