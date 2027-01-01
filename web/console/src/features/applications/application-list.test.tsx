import { Code, ConnectError } from "@connectrpc/connect";
import { ApplicationAuth } from "@minerva/api-client";
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { publishNotification } from "../../lib/live-refetch";
import { renderFeature } from "../../test/render-feature";
import { ApplicationList } from "./application-list";
import { APP_ID, APP_PARAM, APPS_ROUTE, application, createMockApiClients, ENV_ID, PROJECT_ID } from "./test-fixtures";

function renderList(apiClients = createMockApiClients()) {
  renderFeature(
    <CurrentProjectProvider projectId={PROJECT_ID} environmentId={ENV_ID}>
      <Routes>
        <Route path="/o/:org/p/:project/e/:env/applications" element={<ApplicationList apiClients={apiClients} />} />
        <Route path="/o/:org/p/:project/e/:env/applications/:app" element={<p>detail page</p>} />
      </Routes>
    </CurrentProjectProvider>,
    { route: APPS_ROUTE },
  );
  return apiClients;
}

async function openCreateDialog(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole("button", { name: "Create application" }));
  return screen.findByRole("dialog");
}

describe("ApplicationList", () => {
  it("lists the applications of the current environment with endpoint and status", async () => {
    const apiClients = renderList();

    expect(await screen.findByText("web")).toBeTruthy();
    expect(screen.getByRole("link", { name: "https://web-abc123.apps.example.com" })).toBeTruthy();
    expect(within(screen.getByRole("table")).getByText("Running")).toBeTruthy();
    expect(apiClients.applicationAdmin.listApplications).toHaveBeenCalledWith({
      projectId: PROJECT_ID,
      environmentId: ENV_ID,
    });
  });

  it("puts the Status column right after Name so it stays visible when the table scrolls sideways", async () => {
    renderList();

    await screen.findByText("web");
    const headers = within(screen.getByRole("table")).getAllByRole("columnheader");
    expect(headers[0]?.textContent).toContain("Name");
    expect(headers[1]?.textContent).toBe("Status");
  });

  it("shows when each application was created and sorts by it", async () => {
    const older = application({
      applicationId: "66666666-6666-4666-8666-666666666666",
      displayName: "older",
      createTime: { seconds: 1_700_000_000n, nanos: 0 },
    });
    const newer = application({
      applicationId: "77777777-7777-4777-8777-777777777777",
      displayName: "newer",
      createTime: { seconds: 1_800_000_000n, nanos: 0 },
    });
    const apiClients = createMockApiClients({
      applicationAdmin: { listApplications: vi.fn().mockResolvedValue({ applications: [older, newer] }) },
    });
    const user = userEvent.setup();
    renderList(apiClients);

    await screen.findByText("older");
    const table = screen.getByRole("table");
    expect(within(table).getByRole("columnheader", { name: /Created/ })).toBeTruthy();
    expect(table.querySelectorAll("time").length).toBe(2);

    await user.click(within(table).getByRole("button", { name: /Created/ }));
    const names = within(table)
      .getAllByRole("row")
      .slice(1)
      .map((r) => r.textContent ?? "");
    expect(names[0]).toContain("older");
  });

  it("shows a count and narrows the list with the status filter", async () => {
    const user = userEvent.setup();
    const failed = application({
      applicationId: "55555555-5555-4555-8555-555555555555",
      displayName: "broken",
      conditions: [
        { type: "Ready", status: "False", reason: "CrashLoop", message: "exited" },
        { type: "Degraded", status: "True", reason: "CrashLoop", message: "exited" },
      ],
    });
    const apiClients = createMockApiClients({
      applicationAdmin: { listApplications: vi.fn().mockResolvedValue({ applications: [application(), failed] }) },
    });
    renderList(apiClients);

    expect(await screen.findByText("2 of 2")).toBeTruthy();
    await user.selectOptions(screen.getByRole("combobox", { name: "Status" }), "failed");

    expect(screen.getByText("broken")).toBeTruthy();
    expect(screen.queryByText("web")).toBeNull();
    expect(screen.getByText("1 of 2")).toBeTruthy();
  });

  it("links each application to its detail page, named for readability", async () => {
    renderList();

    const link = await screen.findByRole("link", { name: "web" });

    expect(link.getAttribute("href")).toBe(`${APPS_ROUTE}/${APP_PARAM}`);
  });

  it("shows each application's access mode and state", async () => {
    renderList(
      createMockApiClients({
        applicationAdmin: {
          listApplications: vi.fn().mockResolvedValue({
            applications: [application({ accessAuth: ApplicationAuth.PUBLIC, suspended: true })],
          }),
        },
      }),
    );

    expect(await screen.findByText("Public")).toBeTruthy();
    expect(within(screen.getByRole("table")).getByText("Suspended")).toBeTruthy();
  });

  it("opens the create dialog when linked with ?create=1 from the dashboard", async () => {
    renderFeature(
      <CurrentProjectProvider projectId={PROJECT_ID} environmentId={ENV_ID}>
        <Routes>
          <Route
            path="/o/:org/p/:project/e/:env/applications"
            element={<ApplicationList apiClients={createMockApiClients()} />}
          />
        </Routes>
      </CurrentProjectProvider>,
      { route: `${APPS_ROUTE}?create=1` },
    );

    expect(await screen.findByRole("dialog")).toBeTruthy();
  });

  it("shows an empty state when the environment has no applications", async () => {
    renderList(
      createMockApiClients({ applicationAdmin: { listApplications: vi.fn().mockResolvedValue({ applications: [] }) } }),
    );

    expect(await screen.findByText("No applications yet")).toBeTruthy();
  });

  it("offers a retry when the list fails to load", async () => {
    const listApplications = vi
      .fn()
      .mockRejectedValueOnce(new Error("boom"))
      .mockResolvedValue({ applications: [application()] });
    const user = userEvent.setup();
    renderList(createMockApiClients({ applicationAdmin: { listApplications } }));

    await user.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByText("web")).toBeTruthy();
  });

  it("filters the table by the ?q= query param", async () => {
    const listApplications = vi.fn().mockResolvedValue({
      applications: [
        application(),
        application({ applicationId: "55555555-5555-4555-8555-555555555555", displayName: "worker" }),
      ],
    });
    const user = userEvent.setup();
    renderList(createMockApiClients({ applicationAdmin: { listApplications } }));

    await user.type(await screen.findByRole("searchbox", { name: "Filter applications" }), "work");

    expect(screen.queryByText("web")).toBeNull();
    expect(screen.getByText("worker")).toBeTruthy();
    expect(screen.getByTestId("location").textContent).toContain("q=work");
  });

  describe("create", () => {
    async function fillAndSubmit(user: ReturnType<typeof userEvent.setup>) {
      const dialog = await openCreateDialog(user);
      await user.type(within(dialog).getByLabelText("Display name"), "web");
      await user.type(within(dialog).getByLabelText(/^Name/), "web-app");
      return dialog;
    }

    it("creates an application with the entered display name and name, then opens it", async () => {
      const user = userEvent.setup();
      const apiClients = renderList();
      await screen.findByText("web");

      const dialog = await fillAndSubmit(user);
      await user.click(within(dialog).getByRole("button", { name: "Create" }));

      await waitFor(() =>
        expect(apiClients.applicationAdmin.createApplication).toHaveBeenCalledWith({
          projectId: PROJECT_ID,
          environmentId: ENV_ID,
          displayName: "web",
          name: "web-app",
          accessAuth: ApplicationAuth.IAM,
        }),
      );
      expect(await screen.findByText("detail page")).toBeTruthy();
    });

    it("creates a public application when Public access is chosen", async () => {
      const user = userEvent.setup();
      const apiClients = renderList();
      await screen.findByText("web");

      const dialog = await fillAndSubmit(user);
      await user.click(within(dialog).getByRole("combobox", { name: "Access" }));
      await user.click(await screen.findByRole("option", { name: /^Public/ }));
      await user.click(within(dialog).getByRole("button", { name: "Create" }));

      await waitFor(() =>
        expect(apiClients.applicationAdmin.createApplication).toHaveBeenCalledWith(
          expect.objectContaining({ name: "web-app", accessAuth: ApplicationAuth.PUBLIC }),
        ),
      );
    });

    it("retries create while the environment namespace is not ready", async () => {
      const createApplication = vi
        .fn()
        .mockRejectedValueOnce(new ConnectError("namespace not ready", Code.Unavailable))
        .mockResolvedValue(application());
      const user = userEvent.setup();
      const apiClients = renderList(createMockApiClients({ applicationAdmin: { createApplication } }));
      await screen.findByText("web");

      const dialog = await fillAndSubmit(user);
      await user.click(within(dialog).getByRole("button", { name: "Create" }));

      await waitFor(() => expect(apiClients.applicationAdmin.createApplication).toHaveBeenCalledTimes(2));
    });

    it("disables Create while the display name or name is empty", async () => {
      const user = userEvent.setup();
      renderList();
      await screen.findByText("web");

      const dialog = await openCreateDialog(user);
      const create = within(dialog).getByRole("button", { name: "Create" }) as HTMLButtonElement;
      expect(create.disabled).toBe(true);
      await user.type(within(dialog).getByLabelText("Display name"), "web");
      expect(create.disabled).toBe(true);
      await user.type(within(dialog).getByLabelText(/^Name/), "web-app");
      expect(create.disabled).toBe(false);
    });

    it("shows the server's error inside the dialog when create fails", async () => {
      const createApplication = vi.fn().mockRejectedValue(new Error("name already taken"));
      const user = userEvent.setup();
      renderList(createMockApiClients({ applicationAdmin: { createApplication } }));
      await screen.findByText("web");

      const dialog = await fillAndSubmit(user);
      await user.click(within(dialog).getByRole("button", { name: "Create" }));

      expect(await within(dialog).findByText(/name already taken/)).toBeTruthy();
      // A failed submit is about the whole form, not the name field.
      expect(dialog.querySelector('[aria-invalid="true"]')).toBeNull();
    });
  });

  describe("live refresh (ADR-0102)", () => {
    it("refetches when a notification names an application", async () => {
      const apiClients = renderList();
      await screen.findByText("web");

      act(() => publishNotification({ application_id: APP_ID }));

      await waitFor(() => expect(apiClients.applicationAdmin.listApplications).toHaveBeenCalledTimes(2));
    });

    it("polls while the Ready condition is not True and stops when it becomes True", async () => {
      const notReady = application({
        conditions: [{ type: "Ready", status: "False", reason: "Progressing", message: "" }],
      });
      const ready = application({ conditions: [{ type: "Ready", status: "True", reason: "", message: "" }] });
      const listApplications = vi
        .fn()
        .mockResolvedValueOnce({ applications: [notReady] })
        .mockResolvedValue({ applications: [ready] });
      const apiClients = renderList(createMockApiClients({ applicationAdmin: { listApplications } }));

      await waitFor(() => expect(apiClients.applicationAdmin.listApplications).toHaveBeenCalledTimes(2), {
        timeout: 3000,
      });
      await new Promise((r) => setTimeout(r, 2500));
      expect(apiClients.applicationAdmin.listApplications).toHaveBeenCalledTimes(2);
    });
  });
});
