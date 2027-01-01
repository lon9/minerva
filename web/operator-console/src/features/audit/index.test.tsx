import { useAuth } from "@minerva/auth";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { renderFeature } from "../../test/render-feature";
import AuditFeature from "./index";

vi.mock("@minerva/auth", () => ({
  useAuth: vi.fn(),
}));

vi.mock("../../lib/operator-api-clients", () => ({
  buildOperatorApiClients: vi.fn(),
}));

interface AuditPlatformOverrides {
  listPlatformAuditEvents?: ReturnType<typeof vi.fn>;
}

function renderWithProviders(overrides: AuditPlatformOverrides = {}, route = "/") {
  vi.mocked(useAuth).mockReturnValue({} as any);
  vi.mocked(buildOperatorApiClients).mockReturnValue({
    iamAdmin: {} as any,
    projectAdmin: {} as any,
    iamPlatformAdmin: {} as any,
    auditPlatform: {
      listPlatformAuditEvents: vi.fn().mockResolvedValue({ events: [], nextPageToken: "" }),
      ...overrides,
    } as any,
  });

  return renderFeature(<AuditFeature />, { route });
}

describe("AuditFeature", () => {
  beforeEach(() => {
    vi.mocked(useAuth).mockReset();
    vi.mocked(buildOperatorApiClients).mockReset();
  });

  it("lists internal-scope audit events from ListPlatformAuditEvents", async () => {
    renderWithProviders({
      listPlatformAuditEvents: vi.fn().mockResolvedValue({
        events: [
          {
            auditEventId: "event-1",
            actorId: "sa-1",
            actorType: 3, // OPERATOR
            action: "iam.operators.grant",
            resourceType: "operator",
            resourceId: "user-1",
            outcome: 1, // SUCCESS
            sourceService: "iam",
          },
        ],
        nextPageToken: "",
      }),
    });

    await waitFor(() => {
      expect(screen.getByText("iam.operators.grant")).toBeTruthy();
    });
  });

  it("shows an empty state when there are no events", async () => {
    renderWithProviders();

    await waitFor(() => {
      expect(screen.getByText(/no audit events/i)).toBeTruthy();
    });
  });

  it("shows a retryable error when the query fails, never an empty state", async () => {
    const listPlatformAuditEvents = vi
      .fn()
      .mockRejectedValueOnce(new Error("not an operator"))
      .mockResolvedValue({
        events: [{ auditEventId: "e1", action: "iam.operators.grant", outcome: 1, actorType: 3 }],
        nextPageToken: "",
      });
    renderWithProviders({ listPlatformAuditEvents });

    expect(await screen.findByText("Could not load audit events")).toBeTruthy();
    expect(screen.queryByText(/no audit events/i)).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Retry" }));

    expect(await screen.findByText("iam.operators.grant")).toBeTruthy();
  });

  it("re-queries with the selected actor type and keeps it in the URL", async () => {
    const listPlatformAuditEvents = vi.fn().mockResolvedValue({ events: [], nextPageToken: "" });
    renderWithProviders({ listPlatformAuditEvents });
    const user = userEvent.setup();

    await waitFor(() => expect(listPlatformAuditEvents).toHaveBeenCalled());
    await user.click(screen.getByRole("combobox", { name: "Actor type" }));
    await user.click(await screen.findByRole("option", { name: "Operator" }));

    await waitFor(() => {
      expect(listPlatformAuditEvents).toHaveBeenCalledWith(expect.objectContaining({ actorType: 3 }));
    });
    expect(screen.getByTestId("location").textContent).toBe("/?actorType=operator");
  });

  it("opens a shared link with its filters applied", async () => {
    const listPlatformAuditEvents = vi.fn().mockResolvedValue({ events: [], nextPageToken: "" });
    renderWithProviders({ listPlatformAuditEvents }, "/?outcome=denied&action=iam.operators.grant&actorType=operator");

    await waitFor(() =>
      expect(listPlatformAuditEvents).toHaveBeenCalledWith(
        expect.objectContaining({ outcome: 2, action: "iam.operators.grant", actorType: 3 }),
      ),
    );
    expect((screen.getByLabelText("Action") as HTMLInputElement).value).toBe("iam.operators.grant");
  });

  it("does not offer the tenant-only 'operator actions' toggle", async () => {
    renderWithProviders();
    await screen.findByText(/no audit events/i);

    expect(screen.queryByLabelText(/only operator actions/i)).toBeNull();
  });

  it("shows who did what, with the outcome as a badge", async () => {
    renderWithProviders({
      listPlatformAuditEvents: vi.fn().mockResolvedValue({
        events: [
          {
            auditEventId: "e1",
            actorId: "sa-1",
            actorType: 3,
            action: "iam.operators.grant",
            resourceType: "operator",
            resourceId: "user-1",
            outcome: 2,
            sourceService: "iam",
          },
        ],
        nextPageToken: "",
      }),
    });

    const row = (await screen.findByText("iam.operators.grant")).closest("tr") as HTMLElement;
    expect(within(row).getByText("Operator sa-1")).toBeTruthy();
    expect(within(row).getByText("operator/user-1")).toBeTruthy();
    expect(within(row).getByText("Denied")).toBeTruthy();
    expect(within(row).getByText("iam")).toBeTruthy();
  });

  it("advances to the next page using the returned page token and goes back", async () => {
    const listPlatformAuditEvents = vi
      .fn()
      .mockResolvedValueOnce({
        events: [{ auditEventId: "event-1", action: "iam.operators.grant", outcome: 1, actorType: 3 }],
        nextPageToken: "page-2",
      })
      .mockResolvedValueOnce({
        events: [{ auditEventId: "event-2", action: "iam.operators.revoke", outcome: 1, actorType: 3 }],
        nextPageToken: "",
      })
      .mockResolvedValue({
        events: [{ auditEventId: "event-1", action: "iam.operators.grant", outcome: 1, actorType: 3 }],
        nextPageToken: "page-2",
      });
    renderWithProviders({ listPlatformAuditEvents });
    const user = userEvent.setup();

    await screen.findByText("iam.operators.grant");
    await user.click(screen.getByRole("button", { name: "Next page" }));

    await waitFor(() => {
      expect(listPlatformAuditEvents).toHaveBeenLastCalledWith(expect.objectContaining({ pageToken: "page-2" }));
    });
    expect(await screen.findByText("iam.operators.revoke")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "Previous page" }));

    expect(await screen.findByText("iam.operators.grant")).toBeTruthy();
  });
});
