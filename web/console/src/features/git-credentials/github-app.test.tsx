import { type ApiClients, GitCredentialType, GitHubInstallationState } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { GitCredentialList } from "./git-credential-list";
import { GitHubAppCallback } from "./github-app-callback";
import { GITHUB_APP_RETURN_KEY } from "./github-app-panel";

/** Shaped like pkg/githubapp's state: base64url(JSON payload) "." signature. */
function signedState(projectId: string): string {
  const payload = btoa(JSON.stringify({ p: projectId, u: "user-1", e: 1793407969 }))
    .replace(/\+/g, "-")
    .replace(/\//g, "_")
    .replace(/=+$/, "");
  return `${payload}.sig`;
}

const ENVIRONMENTS = [{ environmentId: "env-1", projectId: "project-1", name: "production" }];

const installation = (overrides: Record<string, unknown> = {}) => ({
  githubInstallationId: 7n,
  projectId: "project-1",
  accountLogin: "acme",
  accountType: "Organization",
  repositorySelection: "selected",
  state: GitHubInstallationState.ACTIVE,
  ...overrides,
});

function createClients(github: Record<string, unknown> = {}, credentials: Record<string, unknown> = {}): ApiClients {
  return {
    projectAdmin: { listEnvironments: vi.fn().mockResolvedValue({ environments: ENVIRONMENTS }) },
    gitCredentialAdmin: {
      listGitCredentials: vi.fn().mockResolvedValue({ gitCredentials: [] }),
      createGitCredential: vi.fn().mockResolvedValue({}),
      deleteGitCredential: vi.fn().mockResolvedValue({}),
      ...credentials,
    },
    githubAppAdmin: {
      listGitHubInstallations: vi.fn().mockResolvedValue({ installations: [installation()] }),
      listGitHubRepositories: vi.fn().mockResolvedValue({
        repositories: [
          { repositoryId: 99n, fullName: "acme/web", private: true },
          { repositoryId: 100n, fullName: "acme/api", private: true },
        ],
      }),
      getGitHubInstallUrl: vi
        .fn()
        .mockResolvedValue({ installUrl: "https://github.com/apps/minerva/installations/new?state=s" }),
      completeGitHubInstallation: vi.fn().mockResolvedValue(installation()),
      deleteGitHubInstallation: vi.fn().mockResolvedValue({}),
      ...github,
    },
  } as unknown as ApiClients;
}

function renderWithProviders(ui: React.ReactElement, route = "/git-credentials") {
  return renderFeature(
    <CurrentProjectProvider projectId={"project-1"} environmentId="env-1">
      {ui}
    </CurrentProjectProvider>,
    { route },
  );
}

async function openRegisterDialog(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByRole("button", { name: "Register credential" }));
  return screen.findByRole("dialog");
}

async function choose(label: string, option: string | RegExp) {
  await userEvent.click(screen.getByRole("combobox", { name: label }));
  await userEvent.click(await screen.findByRole("option", { name: option }));
}

describe("GitHub App panel", () => {
  beforeEach(() => {
    window.localStorage.clear();
    window.sessionStorage.clear();
  });

  it("lists the linked accounts with their state", async () => {
    renderWithProviders(<GitCredentialList apiClients={createClients()} />);

    expect(await screen.findByText("acme")).toBeTruthy();
    expect(screen.getByText("Active")).toBeTruthy();
  });

  it("starts the GitHub install in the same window and remembers the page to return to", async () => {
    const assign = vi.fn();
    vi.spyOn(window, "location", "get").mockReturnValue({ ...window.location, assign } as unknown as Location);
    const clients = createClients();
    renderWithProviders(<GitCredentialList apiClients={clients} />);

    await userEvent.click(await screen.findByRole("button", { name: "Connect GitHub" }));

    await waitFor(() =>
      expect(assign).toHaveBeenCalledWith("https://github.com/apps/minerva/installations/new?state=s"),
    );
    expect(clients.githubAppAdmin.getGitHubInstallUrl).toHaveBeenCalledWith({ projectId: "project-1" });
    expect(window.sessionStorage.getItem(GITHUB_APP_RETURN_KEY)).toBe(window.location.pathname);
    vi.restoreAllMocks();
  });

  it("shows the server's message when the GitHub App is not configured", async () => {
    const clients = createClients({
      listGitHubInstallations: vi
        .fn()
        .mockRejectedValue(new Error("[failed_precondition] GitHub App is not configured on this deployment")),
    });

    renderWithProviders(<GitCredentialList apiClients={clients} />);

    expect(await screen.findByText(/not configured on this deployment/i)).toBeTruthy();
  });

  it("unlinks an installation only after a confirmation click", async () => {
    const clients = createClients();
    renderWithProviders(<GitCredentialList apiClients={clients} />);

    await userEvent.click(await screen.findByRole("button", { name: "Unlink" }));
    expect(clients.githubAppAdmin.deleteGitHubInstallation).not.toHaveBeenCalled();
    const dialog = await screen.findByRole("alertdialog");
    await userEvent.click(within(dialog).getByRole("button", { name: "Unlink" }));

    await waitFor(() =>
      expect(clients.githubAppAdmin.deleteGitHubInstallation).toHaveBeenCalledWith({
        projectId: "project-1",
        githubInstallationId: 7n,
      }),
    );
  });

  it("surfaces the refusal when a credential still uses the installation", async () => {
    const clients = createClients({
      deleteGitHubInstallation: vi
        .fn()
        .mockRejectedValue(new Error("[failed_precondition] a git credential still uses this GitHub installation")),
    });
    renderWithProviders(<GitCredentialList apiClients={clients} />);

    await userEvent.click(await screen.findByRole("button", { name: "Unlink" }));
    const dialog = await screen.findByRole("alertdialog");
    await userEvent.click(within(dialog).getByRole("button", { name: "Unlink" }));

    expect(await screen.findByText(/still uses this GitHub installation/i)).toBeTruthy();
  });
});

describe("GitHub App credential form", () => {
  beforeEach(() => {
    window.localStorage.clear();
    window.sessionStorage.clear();
  });

  it("registers a credential for one chosen repository without any host or secret", async () => {
    const clients = createClients();
    renderWithProviders(<GitCredentialList apiClients={clients} />);

    const user = userEvent.setup();
    await openRegisterDialog(user);
    await user.type(screen.getByLabelText("Name"), "acme web");
    await choose("Type", "GitHub App (private repository)");
    await choose("GitHub account", "acme");
    await choose("Repository", "acme/web");
    expect(screen.queryByLabelText("Host")).toBeNull();
    expect(screen.queryByLabelText("Token")).toBeNull();
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Register credential" }));

    await waitFor(() =>
      expect(clients.gitCredentialAdmin.createGitCredential).toHaveBeenCalledWith({
        projectId: "project-1",
        environmentId: "env-1",
        displayName: "acme web",
        type: GitCredentialType.GITHUB_APP,
        githubRepository: { githubInstallationId: 7n, repositoryId: 99n },
      }),
    );
  });

  it("offers only active installations and keeps submit disabled until a repository is chosen", async () => {
    const clients = createClients({
      listGitHubInstallations: vi.fn().mockResolvedValue({
        installations: [
          installation(),
          installation({ githubInstallationId: 8n, accountLogin: "old", state: GitHubInstallationState.SUSPENDED }),
        ],
      }),
    });
    renderWithProviders(<GitCredentialList apiClients={clients} />);

    const user = userEvent.setup();
    await openRegisterDialog(user);
    await user.type(screen.getByLabelText("Name"), "n");
    await choose("Type", "GitHub App (private repository)");
    await user.click(screen.getByRole("combobox", { name: "GitHub account" }));
    await screen.findByRole("option", { name: "acme" });

    expect(screen.queryByRole("option", { name: "old" })).toBeNull();
    await user.click(screen.getByRole("option", { name: "acme" }));
    expect(
      (within(screen.getByRole("dialog")).getByRole("button", { name: "Register credential" }) as HTMLButtonElement)
        .disabled,
    ).toBe(true);
  });

  it("shows the repository of a GitHub App credential in the list", async () => {
    const clients = createClients(
      {},
      {
        listGitCredentials: vi.fn().mockResolvedValue({
          gitCredentials: [
            {
              gitCredentialId: "gcr-aaaaaaaaaa",
              displayName: "acme web",
              type: GitCredentialType.GITHUB_APP,
              host: "github.com",
              githubRepository: { githubInstallationId: 7n, repositoryId: 99n, repositoryFullName: "acme/web" },
            },
          ],
        }),
      },
    );

    renderWithProviders(<GitCredentialList apiClients={clients} />);

    expect(await screen.findByText("acme/web")).toBeTruthy();
    expect(screen.getAllByText("GitHub App").length).toBeGreaterThan(0);
  });
});

describe("GitHub App callback", () => {
  beforeEach(() => {
    window.localStorage.clear();
    window.sessionStorage.clear();
  });

  it("completes the link with exactly what GitHub sent, using the project named in the state", async () => {
    const state = signedState("project-9");
    const clients = createClients();

    renderWithProviders(
      <GitHubAppCallback apiClients={clients} />,
      `/github-app/callback?installation_id=7&code=abc&state=${state}&setup_action=install`,
    );

    await waitFor(() =>
      expect(clients.githubAppAdmin.completeGitHubInstallation).toHaveBeenCalledWith({
        projectId: "project-9",
        githubInstallationId: 7n,
        code: "abc",
        state,
      }),
    );
    expect(await screen.findByText("Connected acme.")).toBeTruthy();
  });

  it("completes a redirect that did not start from this tab, such as Redirect on update", async () => {
    window.sessionStorage.clear();
    const clients = createClients();

    renderWithProviders(
      <GitHubAppCallback apiClients={clients} />,
      `/github-app/callback?installation_id=7&code=abc&state=${signedState("project-9")}&setup_action=update`,
    );

    await waitFor(() => expect(clients.githubAppAdmin.completeGitHubInstallation).toHaveBeenCalled());
    expect(vi.mocked(clients.githubAppAdmin.completeGitHubInstallation).mock.calls[0][0]).toMatchObject({
      projectId: "project-9",
    });
  });

  it("does not call the server when the state names no project", async () => {
    const clients = createClients();

    renderWithProviders(
      <GitHubAppCallback apiClients={clients} />,
      "/github-app/callback?installation_id=7&code=abc&state=not-a-state",
    );

    expect(await screen.findByText(/needs the installation details/i)).toBeTruthy();
    expect(clients.githubAppAdmin.completeGitHubInstallation).not.toHaveBeenCalled();
  });

  it("does not call the server when the redirect is incomplete", async () => {
    const clients = createClients();

    renderWithProviders(
      <GitHubAppCallback apiClients={clients} />,
      `/github-app/callback?installation_id=7&state=${signedState("project-9")}`,
    );

    expect(await screen.findByText(/needs the installation details/i)).toBeTruthy();
    expect(clients.githubAppAdmin.completeGitHubInstallation).not.toHaveBeenCalled();
  });

  it("shows the server's error, for example an installation the user cannot access", async () => {
    const clients = createClients({
      completeGitHubInstallation: vi
        .fn()
        .mockRejectedValue(new Error("[permission_denied] the GitHub user cannot access this installation")),
    });

    renderWithProviders(
      <GitHubAppCallback apiClients={clients} />,
      `/github-app/callback?installation_id=7&code=abc&state=${signedState("project-9")}`,
    );

    expect(await screen.findByText(/cannot access this installation/i)).toBeTruthy();
  });
});
