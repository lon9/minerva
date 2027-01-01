import { Code, ConnectError } from "@connectrpc/connect";
import { ActorType, type ApiClients, Outcome } from "@minerva/api-client";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { CurrentOrganizationProvider } from "../../lib/current-organization-context";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { AuditEventList } from "./audit-event-list";

const PROJECT_ID = "project-123";

function createMockApiClients(
  overrides: Record<string, unknown> = {},
  iamOverrides: Record<string, unknown> = {},
): ApiClients {
  return {
    iamAdmin: {
      listUsers: vi.fn().mockResolvedValue({ users: [] }),
      listServiceAccounts: vi.fn().mockResolvedValue({ serviceAccounts: [] }),
      listGroups: vi.fn().mockResolvedValue({ groups: [] }),
      ...iamOverrides,
    },
    audit: {
      listAuditEvents: vi.fn().mockResolvedValue({ events: [], nextPageToken: "" }),
      getRetentionPolicy: vi.fn().mockResolvedValue({ projectId: PROJECT_ID, retentionClass: 2, archiveEnabled: true }),
      ...overrides,
    },
  } as unknown as ApiClients;
}

function renderAudit(apiClients: ApiClients, route = "/audit") {
  return renderFeature(
    <CurrentOrganizationProvider organizationId="org-1">
      <CurrentProjectProvider projectId={PROJECT_ID}>
        <AuditEventList apiClients={apiClients} />
      </CurrentProjectProvider>
    </CurrentOrganizationProvider>,
    { route },
  );
}

const event = (overrides: Record<string, unknown> = {}) => ({
  auditEventId: "event-1",
  projectId: PROJECT_ID,
  occurTime: { seconds: 1_700_000_000n, nanos: 0 },
  actorType: ActorType.USER,
  actorId: "user-1",
  action: "project.projects.create",
  resourceType: "project",
  resourceId: PROJECT_ID,
  outcome: Outcome.SUCCESS,
  sourceService: "project",
  ...overrides,
});

const lastRequest = (clients: ApiClients) => (clients.audit.listAuditEvents as any).mock.calls.at(-1)[0];

async function choose(user: ReturnType<typeof userEvent.setup>, name: string, option: string) {
  await user.click(screen.getByRole("combobox", { name }));
  await user.click(await screen.findByRole("option", { name: option }));
}

describe("AuditEventList", () => {
  it("fetches and renders events for the project", async () => {
    const clients = createMockApiClients({
      listAuditEvents: vi.fn().mockResolvedValue({ events: [event()], nextPageToken: "" }),
    });

    renderAudit(clients);

    expect(await screen.findByText("project.projects.create")).toBeTruthy();
    expect(clients.audit.listAuditEvents).toHaveBeenCalledWith(expect.objectContaining({ projectId: PROJECT_ID }));
  });

  it("shows the email of a member and the name of a service account as the Actor, keeping the id reachable", async () => {
    const clients = createMockApiClients(
      {
        listAuditEvents: vi.fn().mockResolvedValue({
          events: [
            event({ auditEventId: "e1", actorType: ActorType.USER, actorId: "user-1" }),
            event({ auditEventId: "e2", actorType: ActorType.SERVICE_ACCOUNT, actorId: "sa-1" }),
            event({ auditEventId: "e3", actorType: ActorType.USER, actorId: "user-outside" }),
          ],
          nextPageToken: "",
        }),
      },
      {
        listUsers: vi.fn().mockResolvedValue({ users: [{ userId: "user-1", email: "alice@example.com" }] }),
        listServiceAccounts: vi
          .fn()
          .mockResolvedValue({ serviceAccounts: [{ serviceAccountId: "sa-1", name: "deployer" }] }),
      },
    );

    renderAudit(clients);

    expect(await screen.findByText("alice@example.com")).toBeTruthy();
    expect(screen.getByText("deployer")).toBeTruthy();
    // A principal outside the Organization stays an id.
    expect(screen.getByText("user-out")).toBeTruthy();
  });

  it("shows an empty state when there are no events", async () => {
    renderAudit(createMockApiClients());

    expect(await screen.findByText("No audit events yet")).toBeTruthy();
  });

  it("renders actor, resource, and outcome details for each event", async () => {
    const clients = createMockApiClients({
      listAuditEvents: vi.fn().mockResolvedValue({
        events: [
          event({
            actorType: ActorType.OPERATOR,
            actorId: "operator-1",
            action: "iam.rolebindings.create",
            resourceType: "role_binding",
            resourceId: "binding-1",
            outcome: Outcome.DENIED,
            sourceService: "iam",
          }),
        ],
        nextPageToken: "",
      }),
    });

    renderAudit(clients);

    const row = (await screen.findByText("iam.rolebindings.create")).closest("tr") as HTMLElement;
    // Ids are shortened in the cell; the full value stays in the tooltip.
    expect(within(row).getByTitle("operator-1")).toBeTruthy();
    expect(within(row).getByText("role_binding")).toBeTruthy();
    expect(within(row).getByTitle("binding-1")).toBeTruthy();
    expect(within(row).getByText("Denied")).toBeTruthy();
  });

  it("links the resource to its screen when the event metadata names the Environment", async () => {
    const clients = createMockApiClients({
      listAuditEvents: vi.fn().mockResolvedValue({
        events: [
          event({
            action: "application.applications.create",
            resourceType: "application",
            resourceId: "app-1",
            metadata: '{"environment_id":"e-1"}',
          }),
          event({
            auditEventId: "event-2",
            action: "iam.rolebindings.create",
            resourceType: "role_binding",
            resourceId: "rb-1",
            metadata: "{}",
          }),
        ],
        nextPageToken: "",
      }),
    });

    renderFeature(
      <CurrentOrganizationProvider organizationId="org-1">
        <CurrentProjectProvider projectId={PROJECT_ID}>
          <Routes>
            <Route path="/o/:org/p/:project/audit" element={<AuditEventList apiClients={clients} />} />
          </Routes>
        </CurrentProjectProvider>
      </CurrentOrganizationProvider>,
      { route: "/o/acme-o1/p/p-1/audit" },
    );

    const link = await screen.findByRole("link", { name: "application" });
    expect(link.getAttribute("href")).toBe(`/o/acme-o1/p/${PROJECT_ID}/e/e-1/applications/app-1`);
    expect(screen.queryByRole("link", { name: "role_binding" })).toBeNull();
  });

  it("sends the entered filters to ListAuditEvents and keeps them in the URL", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients();
    renderAudit(clients);
    await screen.findByText("No audit events yet");

    await user.type(screen.getByLabelText("Actor ID"), "user-9");
    await choose(user, "Actor type", "Service account");
    await user.type(screen.getByLabelText("Action"), "iam.groups.create");
    await user.type(screen.getByLabelText("Resource type"), "group");
    await user.type(screen.getByLabelText("Resource ID"), "group-1");
    await choose(user, "Outcome", "Error");
    fireEvent.change(screen.getByLabelText("From"), { target: { value: "2026-01-01" } });
    fireEvent.change(screen.getByLabelText("To"), { target: { value: "2026-01-31" } });

    await waitFor(() =>
      expect(lastRequest(clients)).toEqual(
        expect.objectContaining({
          projectId: PROJECT_ID,
          actorId: "user-9",
          actorType: ActorType.SERVICE_ACCOUNT,
          action: "iam.groups.create",
          resourceType: "group",
          resourceId: "group-1",
          outcome: Outcome.ERROR,
        }),
      ),
    );
    expect(lastRequest(clients).startTime).toBeTruthy();
    expect(lastRequest(clients).endTime).toBeTruthy();
    const location = screen.getByTestId("location").textContent ?? "";
    expect(location).toContain("actorId=user-9");
    expect(location).toContain("outcome=error");
    expect(location).toContain("from=2026-01-01");
  });

  it("restores the filters from a shared URL", async () => {
    const clients = createMockApiClients();

    renderAudit(clients, "/audit?actorId=user-9&outcome=denied&actorType=operator");

    await waitFor(() =>
      expect(lastRequest(clients)).toEqual(
        expect.objectContaining({ actorId: "user-9", outcome: Outcome.DENIED, actorType: ActorType.OPERATOR }),
      ),
    );
    expect((screen.getByLabelText("Actor ID") as HTMLInputElement).value).toBe("user-9");
  });

  it("shows only operator actions with a single click", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients();
    renderAudit(clients);
    await screen.findByText("No audit events yet");

    await user.click(screen.getByLabelText("Show only operator actions"));

    await waitFor(() =>
      expect(lastRequest(clients)).toEqual(expect.objectContaining({ actorType: ActorType.OPERATOR })),
    );
  });

  it("always notes that recently recorded events may take a few seconds to appear", async () => {
    renderAudit(createMockApiClients());

    expect(await screen.findByText(/take a few seconds to appear/i)).toBeTruthy();
  });

  it("warns that events will be deleted when archiving is not enabled", async () => {
    const clients = createMockApiClients({
      getRetentionPolicy: vi
        .fn()
        .mockResolvedValue({ projectId: PROJECT_ID, retentionClass: 2, archiveEnabled: false }),
    });

    renderAudit(clients);

    expect(await screen.findByText(/will be deleted/i)).toBeTruthy();
  });

  it("does not warn about deletion when archiving is enabled", async () => {
    renderAudit(createMockApiClients());

    await screen.findByText("No audit events yet");
    expect(screen.queryByText(/will be deleted/i)).toBeNull();
  });

  it("shows a retryable error when the list fails to load", async () => {
    const clients = createMockApiClients({
      listAuditEvents: vi.fn().mockRejectedValue(new ConnectError("down", Code.Unavailable)),
    });

    renderAudit(clients);

    expect(await screen.findByText("Could not load audit events")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  it("shows a friendly message instead of the raw server error when permission is denied", async () => {
    const clients = createMockApiClients({
      listAuditEvents: vi.fn().mockRejectedValue(new ConnectError("principal lacks audit.read", Code.PermissionDenied)),
    });

    renderAudit(clients);

    expect(await screen.findByText(/do not have permission/i)).toBeTruthy();
    expect(screen.queryByText(/principal lacks/i)).toBeNull();
  });

  it("paginates using the next page token and back again", async () => {
    const pageOne = { events: [event({ auditEventId: "event-1", action: "page.one" })], nextPageToken: "cursor-2" };
    const listAuditEvents = vi
      .fn()
      .mockResolvedValueOnce(pageOne)
      .mockResolvedValueOnce({ events: [event({ auditEventId: "event-2", action: "page.two" })], nextPageToken: "" })
      .mockResolvedValue(pageOne);
    const clients = createMockApiClients({ listAuditEvents });
    const user = userEvent.setup();
    renderAudit(clients);

    expect(await screen.findByText("page.one")).toBeTruthy();
    expect((screen.getByRole("button", { name: "Previous page" }) as HTMLButtonElement).disabled).toBe(true);

    await user.click(screen.getByRole("button", { name: "Next page" }));

    expect(await screen.findByText("page.two")).toBeTruthy();
    expect(lastRequest(clients)).toEqual(expect.objectContaining({ pageToken: "cursor-2" }));
    expect((screen.getByRole("button", { name: "Next page" }) as HTMLButtonElement).disabled).toBe(true);

    await user.click(screen.getByRole("button", { name: "Previous page" }));

    expect(await screen.findByText("page.one")).toBeTruthy();
  });

  it("returns to the first page when a filter changes", async () => {
    const listAuditEvents = vi
      .fn()
      .mockResolvedValue({ events: [event({ action: "page.one" })], nextPageToken: "cursor-2" });
    const clients = createMockApiClients({ listAuditEvents });
    const user = userEvent.setup();
    renderAudit(clients);
    await screen.findByText("page.one");
    await user.click(screen.getByRole("button", { name: "Next page" }));
    await waitFor(() => expect(lastRequest(clients).pageToken).toBe("cursor-2"));

    await user.type(screen.getByLabelText("Action"), "x");

    await waitFor(() => expect(lastRequest(clients)).toEqual(expect.objectContaining({ pageToken: "", action: "x" })));
  });
});
