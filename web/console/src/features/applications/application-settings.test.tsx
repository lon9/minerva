import { Code, ConnectError } from "@connectrpc/connect";
import { type ApiClients, ApplicationAuth, ScalingMetric } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { ApplicationRoutes } from "./application-routes";
import { APP_ID, APP_PARAM, APPS_ROUTE, application, createMockApiClients, ENV_ID, PROJECT_ID } from "./test-fixtures";

const target = { projectId: PROJECT_ID, environmentId: ENV_ID, applicationId: APP_ID };
const SCALING = { minReplicas: 1, maxReplicas: 3, metric: ScalingMetric.CPU, targetUtilization: 70 };

function renderSettings(
  overrides: Record<string, Record<string, unknown>> = {},
  appOverrides: Record<string, unknown> = {},
): ApiClients {
  const apiClients = createMockApiClients({
    ...overrides,
    applicationAdmin: {
      getApplication: vi.fn().mockResolvedValue(application(appOverrides)),
      ...overrides.applicationAdmin,
    },
  });
  renderFeature(
    <CurrentProjectProvider projectId={PROJECT_ID} environmentId={ENV_ID}>
      <Routes>
        <Route
          path="/o/:org/p/:project/e/:env/applications/*"
          element={<ApplicationRoutes apiClients={apiClients} />}
        />
      </Routes>
    </CurrentProjectProvider>,
    { route: `${APPS_ROUTE}/${APP_PARAM}/settings` },
  );
  return apiClients;
}

describe("ApplicationSettings", () => {
  describe("volumes", () => {
    it("replaces the whole mount list with the volumes path and the etag it read", async () => {
      const user = userEvent.setup();
      const apiClients = renderSettings();

      await user.click(await screen.findByRole("button", { name: "Add volume" }));
      await user.click(screen.getByRole("combobox", { name: "Volume" }));
      await user.click(await screen.findByRole("option", { name: "uploads" }));
      await user.type(screen.getByRole("textbox", { name: "Mount path" }), "/data");
      await user.click(screen.getByRole("button", { name: "Save volumes" }));

      await waitFor(() =>
        expect(apiClients.applicationAdmin.updateApplication).toHaveBeenCalledWith({
          ...target,
          resource: { volumes: [{ volumeId: "vol-1", mountPath: "/data" }], etag: "etag-1" },
          updateMask: { paths: ["volumes"] },
        }),
      );
    });
  });

  describe("access", () => {
    it("keeps Save off until the access mode is changed, then saves it explicitly", async () => {
      const user = userEvent.setup();
      const apiClients = renderSettings();

      const select = await screen.findByRole("combobox", { name: "Access" });
      expect(select.textContent).toContain("IAM");
      const save = screen.getByRole("button", { name: "Save access" }) as HTMLButtonElement;
      expect(save.disabled).toBe(true);
      await user.click(select);
      await user.click(await screen.findByRole("option", { name: /^IAM/ }));
      expect(save.disabled).toBe(true);
      expect(apiClients.applicationAdmin.updateApplication).not.toHaveBeenCalled();
    });

    it("asks for confirmation before opening the endpoint to the public", async () => {
      const user = userEvent.setup();
      const apiClients = renderSettings();

      await user.click(await screen.findByRole("combobox", { name: "Access" }));
      await user.click(await screen.findByRole("option", { name: /^Public/ }));
      await user.click(screen.getByRole("button", { name: "Save access" }));

      expect(apiClients.applicationAdmin.updateApplication).not.toHaveBeenCalled();
      const dialog = await screen.findByRole("alertdialog");
      await user.click(within(dialog).getByRole("button", { name: "Make public" }));

      await waitFor(() =>
        expect(apiClients.applicationAdmin.updateApplication).toHaveBeenCalledWith({
          ...target,
          resource: { accessAuth: ApplicationAuth.PUBLIC, etag: "etag-1" },
          updateMask: { paths: ["access_auth"] },
        }),
      );
      expect(await screen.findByText("Access updated")).toBeTruthy();
    });

    it("saves a switch back to IAM without a confirmation", async () => {
      const user = userEvent.setup();
      const apiClients = renderSettings({}, { accessAuth: ApplicationAuth.PUBLIC });

      await user.click(await screen.findByRole("combobox", { name: "Access" }));
      await user.click(await screen.findByRole("option", { name: /^IAM/ }));
      await user.click(screen.getByRole("button", { name: "Save access" }));

      await waitFor(() =>
        expect(apiClients.applicationAdmin.updateApplication).toHaveBeenCalledWith({
          ...target,
          resource: { accessAuth: ApplicationAuth.IAM, etag: "etag-1" },
          updateMask: { paths: ["access_auth"] },
        }),
      );
    });
  });

  describe("auto-activate", () => {
    it("shows the value the server holds and saves a change at once", async () => {
      const user = userEvent.setup();
      const apiClients = renderSettings({
        applicationAdmin: {
          getAutoActivate: vi.fn().mockResolvedValue({ autoActivate: false }),
          setAutoActivate: vi.fn().mockResolvedValue({ autoActivate: true }),
        },
      });

      const toggle = await screen.findByRole("switch", { name: "Auto-activate" });
      await waitFor(() => expect(toggle.getAttribute("aria-checked")).toBe("false"));
      expect(screen.getByText(/applies to every application in this environment/i)).toBeTruthy();
      await user.click(toggle);

      await waitFor(() =>
        expect(apiClients.applicationAdmin.setAutoActivate).toHaveBeenCalledWith({
          projectId: PROJECT_ID,
          environmentId: ENV_ID,
          autoActivate: true,
        }),
      );
      await waitFor(() => expect(toggle.getAttribute("aria-checked")).toBe("true"));
    });

    it("shows on when the server holds on and keeps the old value when the change fails", async () => {
      const user = userEvent.setup();
      renderSettings({
        applicationAdmin: {
          getAutoActivate: vi.fn().mockResolvedValue({ autoActivate: true }),
          setAutoActivate: vi.fn().mockRejectedValue(new ConnectError("denied", Code.PermissionDenied)),
        },
      });

      const toggle = await screen.findByRole("switch", { name: "Auto-activate" });
      await waitFor(() => expect(toggle.getAttribute("aria-checked")).toBe("true"));
      await user.click(toggle);

      expect(await screen.findByText(/don.t have permission/i)).toBeTruthy();
      expect(toggle.getAttribute("aria-checked")).toBe("true");
    });
  });

  describe("scaling policy", () => {
    it("keeps Save off until the policy differs from the stored one", async () => {
      const user = userEvent.setup();
      renderSettings({}, { scaling: SCALING });

      const save = (await screen.findByRole("button", { name: "Save scaling" })) as HTMLButtonElement;
      expect(save.disabled).toBe(true);
      await user.clear(screen.getByLabelText("Max replicas"));
      await user.type(screen.getByLabelText("Max replicas"), "5");
      expect(save.disabled).toBe(false);
    });

    it("prefills the editor with the current scaling policy", async () => {
      renderSettings({}, { scaling: SCALING });

      expect(((await screen.findByLabelText("Min replicas")) as HTMLInputElement).value).toBe("1");
      expect((screen.getByLabelText("Max replicas") as HTMLInputElement).value).toBe("3");
      expect(screen.getByRole("combobox", { name: "Metric" }).textContent).toContain("CPU");
      expect((screen.getByLabelText("Target utilization (%)") as HTMLInputElement).value).toBe("70");
    });

    it("saves the edited scaling policy with UpdateApplication", async () => {
      const user = userEvent.setup();
      const apiClients = renderSettings({}, { scaling: SCALING });

      await user.clear(await screen.findByLabelText("Max replicas"));
      await user.type(screen.getByLabelText("Max replicas"), "5");
      await user.click(screen.getByRole("combobox", { name: "Metric" }));
      await user.click(await screen.findByRole("option", { name: "Memory" }));
      await user.click(screen.getByRole("button", { name: "Save scaling" }));

      await waitFor(() =>
        expect(apiClients.applicationAdmin.updateApplication).toHaveBeenCalledWith({
          ...target,
          resource: {
            scaling: { minReplicas: 1, maxReplicas: 5, metric: ScalingMetric.MEMORY, targetUtilization: 70 },
            etag: "etag-1",
          },
          updateMask: { paths: ["scaling"] },
        }),
      );
      expect(await screen.findByText("Scaling policy updated")).toBeTruthy();
    });

    it("rejects max replicas below min replicas without calling the server", async () => {
      const user = userEvent.setup();
      const apiClients = renderSettings({}, { scaling: SCALING });

      await user.clear(await screen.findByLabelText("Min replicas"));
      await user.type(screen.getByLabelText("Min replicas"), "4");
      await user.click(screen.getByRole("button", { name: "Save scaling" }));

      expect(await screen.findByText("Max replicas must be at least min replicas.")).toBeTruthy();
      expect(apiClients.applicationAdmin.updateApplication).not.toHaveBeenCalled();
    });

    it("rejects a target utilization outside 1-100", async () => {
      const user = userEvent.setup();
      const apiClients = renderSettings({}, { scaling: SCALING });

      await user.clear(await screen.findByLabelText("Target utilization (%)"));
      await user.type(screen.getByLabelText("Target utilization (%)"), "150");
      await user.click(screen.getByRole("button", { name: "Save scaling" }));

      expect(await screen.findByText("Target utilization must be between 1 and 100.")).toBeTruthy();
      expect(apiClients.applicationAdmin.updateApplication).not.toHaveBeenCalled();
    });

    it("toasts the server's error when the update fails", async () => {
      const updateApplication = vi.fn().mockRejectedValue(new ConnectError("permission denied", Code.PermissionDenied));
      const user = userEvent.setup();
      renderSettings({ applicationAdmin: { updateApplication } }, { scaling: SCALING });

      await user.clear(await screen.findByLabelText("Max replicas"));
      await user.type(screen.getByLabelText("Max replicas"), "5");
      await user.click(screen.getByRole("button", { name: "Save scaling" }));

      expect(await screen.findByText(/don.t have permission/i)).toBeTruthy();
    });
  });

  describe("git push builds", () => {
    const autoBuild = {
      enabled: true,
      url: "https://github.com/acme/web.git",
      builder: "buildpacks",
      branch: "main",
      contextDir: "",
      dockerfilePath: "",
      credentialRef: "",
    };

    it("prefills the editor with the current auto build settings", async () => {
      renderSettings({}, { autoBuild });

      expect(((await screen.findByLabelText("Build on push")) as HTMLInputElement).checked).toBe(true);
      expect((screen.getByLabelText("Git URL") as HTMLInputElement).value).toBe(autoBuild.url);
      expect((screen.getByLabelText("Branch") as HTMLInputElement).value).toBe("main");
      expect(screen.getByRole("combobox", { name: "Builder" }).textContent).toContain("buildpacks");
    });

    it("saves the settings as a whole with UpdateApplication", async () => {
      const user = userEvent.setup();
      const apiClients = renderSettings();

      await user.click(await screen.findByLabelText("Build on push"));
      await user.type(screen.getByLabelText("Git URL"), "https://github.com/acme/web.git");
      await user.type(screen.getByLabelText("Branch"), "main");
      await user.type(screen.getByLabelText("Context directory"), "services/api");
      expect(screen.queryByLabelText("Dockerfile path")).toBeNull();
      await user.click(screen.getByRole("combobox", { name: "Builder" }));
      await user.click(await screen.findByRole("option", { name: "buildkit" }));
      await user.type(screen.getByLabelText("Dockerfile path"), "deploy/Dockerfile");
      await user.click(await screen.findByRole("combobox", { name: "Git credential (private repositories)" }));
      await user.click(await screen.findByRole("option", { name: /deploy key/ }));
      await user.click(screen.getByRole("button", { name: "Save Git push settings" }));

      await waitFor(() =>
        expect(apiClients.applicationAdmin.updateApplication).toHaveBeenCalledWith({
          ...target,
          resource: {
            autoBuild: {
              enabled: true,
              url: "https://github.com/acme/web.git",
              builder: "buildkit",
              branch: "main",
              contextDir: "services/api",
              dockerfilePath: "deploy/Dockerfile",
              credentialRef: "deploy-key",
            },
            etag: "etag-1",
          },
          updateMask: { paths: ["auto_build"] },
        }),
      );
      expect(await screen.findByText("Git push settings updated")).toBeTruthy();
    });

    it("saves without a Git URL once a GitHub App credential names the repository", async () => {
      const user = userEvent.setup();
      const apiClients = renderSettings({
        gitCredentialAdmin: {
          listGitCredentials: vi.fn().mockResolvedValue({
            gitCredentials: [
              {
                gitCredentialId: "gcr-app",
                displayName: "acme web",
                type: 3,
                host: "github.com",
                githubRepository: { repositoryFullName: "acme/web" },
              },
            ],
          }),
        },
      });

      await user.click(await screen.findByLabelText("Build on push"));
      await user.type(screen.getByLabelText("Branch"), "main");
      await user.click(screen.getByRole("combobox", { name: "Git credential (private repositories)" }));
      await user.click(await screen.findByRole("option", { name: /acme web/ }));
      expect(await screen.findByPlaceholderText("Taken from the credential: acme/web")).toBeTruthy();
      await user.click(screen.getByRole("button", { name: "Save Git push settings" }));

      await waitFor(() =>
        expect(apiClients.applicationAdmin.updateApplication).toHaveBeenCalledWith(
          expect.objectContaining({
            resource: {
              autoBuild: expect.objectContaining({ enabled: true, url: "", branch: "main", credentialRef: "gcr-app" }),
              etag: "etag-1",
            },
            updateMask: { paths: ["auto_build"] },
          }),
        ),
      );
    });

    it("rejects enabling without a URL or branch before calling the server", async () => {
      const user = userEvent.setup();
      const apiClients = renderSettings();

      await user.click(await screen.findByLabelText("Build on push"));
      await user.click(screen.getByRole("button", { name: "Save Git push settings" }));

      expect(await screen.findByText("Git URL and branch are required when building on push.")).toBeTruthy();
      expect(apiClients.applicationAdmin.updateApplication).not.toHaveBeenCalled();
    });

    it("shows the new webhook secret and path once after regenerating", async () => {
      const rotateWebhookSecret = vi
        .fn()
        .mockResolvedValue({ secret: "s3cret-value", webhookPath: "/webhooks/git/app-1" });
      const user = userEvent.setup();
      const apiClients = renderSettings({ applicationAdmin: { rotateWebhookSecret } });

      await user.click(await screen.findByRole("button", { name: "Regenerate webhook secret" }));

      expect(await screen.findByText("s3cret-value")).toBeTruthy();
      expect(screen.getByText("/webhooks/git/app-1")).toBeTruthy();
      expect(apiClients.applicationAdmin.rotateWebhookSecret).toHaveBeenCalledWith(target);
    });

    it("surfaces a server error from regenerating the secret", async () => {
      const rotateWebhookSecret = vi
        .fn()
        .mockRejectedValue(new ConnectError("not configured", Code.FailedPrecondition));
      const user = userEvent.setup();
      renderSettings({ applicationAdmin: { rotateWebhookSecret } });

      await user.click(await screen.findByRole("button", { name: "Regenerate webhook secret" }));

      expect(await screen.findByText(/not configured/)).toBeTruthy();
    });
  });

  it("scopes the custom domains section to the application", async () => {
    const apiClients = renderSettings();

    expect(await screen.findByText(/no custom domains/i)).toBeTruthy();
    expect(apiClients.routing.listCustomDomains).toHaveBeenCalledWith(
      expect.objectContaining({ projectId: PROJECT_ID, environmentId: ENV_ID, applicationId: APP_ID }),
    );
  });

  describe("delete", () => {
    async function openDeleteDialog(user: ReturnType<typeof userEvent.setup>) {
      await user.click(await screen.findByRole("button", { name: "Delete application" }));
      return screen.findByRole("alertdialog");
    }

    it("requires typing the application ID, then deletes and returns to the list", async () => {
      const user = userEvent.setup();
      const apiClients = renderSettings();

      const dialog = await openDeleteDialog(user);
      const confirm = within(dialog).getByRole("button", { name: "Delete application" }) as HTMLButtonElement;
      expect(confirm.disabled).toBe(true);
      await user.type(within(dialog).getByLabelText("Type the application name (web) to confirm"), "web");
      expect(confirm.disabled).toBe(false);
      await user.click(confirm);

      await waitFor(() => expect(apiClients.applicationAdmin.deleteApplication).toHaveBeenCalledWith(target));
      await waitFor(() => expect(screen.getByTestId("location").textContent).toBe(APPS_ROUTE));
    });

    it("toasts the server's error when deletion fails", async () => {
      const deleteApplication = vi.fn().mockRejectedValue(new Error("application has releases"));
      const user = userEvent.setup();
      renderSettings({ applicationAdmin: { deleteApplication } });

      const dialog = await openDeleteDialog(user);
      await user.type(within(dialog).getByLabelText(/Type the application name/), "web");
      await user.click(within(dialog).getByRole("button", { name: "Delete application" }));

      expect(await screen.findByText(/application has releases/)).toBeTruthy();
    });
  });
});
