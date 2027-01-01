import { Code, ConnectError } from "@connectrpc/connect";
import { type ApiClients, GitCredentialType } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { GitCredentialList } from "./git-credential-list";

const ENVIRONMENTS = [{ environmentId: "env-1", projectId: "project-1", name: "production" }];

const credential = (overrides: Record<string, unknown> = {}) => ({
  gitCredentialId: "gcr-aaaaaaaaaa",
  projectId: "project-1",
  environmentId: "env-1",
  displayName: "github pat",
  type: GitCredentialType.HTTPS_TOKEN,
  host: "github.com",
  ...overrides,
});

function createMockApiClients(overrides: Record<string, unknown> = {}): ApiClients {
  return {
    projectAdmin: { listEnvironments: vi.fn().mockResolvedValue({ environments: ENVIRONMENTS }) },
    gitCredentialAdmin: {
      listGitCredentials: vi.fn().mockResolvedValue({ gitCredentials: [] }),
      createGitCredential: vi.fn().mockResolvedValue(credential()),
      deleteGitCredential: vi.fn().mockResolvedValue({}),
      ...overrides,
    },
    githubAppAdmin: {
      listGitHubInstallations: vi.fn().mockResolvedValue({ installations: [] }),
      listGitHubRepositories: vi.fn().mockResolvedValue({ repositories: [] }),
    },
  } as unknown as ApiClients;
}

function renderList(clients: ApiClients, route = "/") {
  return renderFeature(
    <CurrentProjectProvider projectId="project-1" environmentId="env-1">
      <GitCredentialList apiClients={clients} />
    </CurrentProjectProvider>,
    { route },
  );
}

async function openRegisterDialog(user: ReturnType<typeof userEvent.setup>) {
  await user.click((await screen.findAllByRole("button", { name: "Register credential" }))[0]);
  return screen.findByRole("dialog");
}

async function chooseType(dialog: HTMLElement, option: string) {
  await userEvent.click(within(dialog).getByRole("combobox", { name: "Type" }));
  await userEvent.click(await screen.findByRole("option", { name: option }));
}

async function chooseRowAction(user: ReturnType<typeof userEvent.setup>, item: string): Promise<void> {
  await user.click((await screen.findAllByRole("button", { name: /^Actions for / }))[0]);
  await user.click(await screen.findByRole("menuitem", { name: item }));
}

describe("GitCredentialList", () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  it("lists the credentials of the current environment with their type and host", async () => {
    const clients = createMockApiClients({
      listGitCredentials: vi.fn().mockResolvedValue({
        gitCredentials: [
          credential(),
          credential({
            gitCredentialId: "gcr-bbbbbbbbbb",
            displayName: "deploy key",
            type: GitCredentialType.SSH_KEY,
            host: "git.example.com",
          }),
        ],
      }),
    });

    renderList(clients);

    expect(await screen.findByText("github pat")).toBeTruthy();
    expect(screen.getByText("deploy key")).toBeTruthy();
    expect(screen.getByText("git.example.com")).toBeTruthy();
    expect(screen.getByText("gcr-aaaaaaaaaa")).toBeTruthy();
    expect(clients.gitCredentialAdmin.listGitCredentials).toHaveBeenCalledWith({
      projectId: "project-1",
      environmentId: "env-1",
    });
  });

  it("registers an https token and closes the dialog", async () => {
    const clients = createMockApiClients();
    const user = userEvent.setup();
    renderList(clients);

    const dialog = await openRegisterDialog(user);
    await user.type(within(dialog).getByLabelText("Name"), "github pat");
    await user.type(within(dialog).getByLabelText("Host"), "github.com");
    await user.type(within(dialog).getByLabelText("Token"), "ghp_secret");
    await user.click(within(dialog).getByRole("button", { name: "Register credential" }));

    await waitFor(() =>
      expect(clients.gitCredentialAdmin.createGitCredential).toHaveBeenCalledWith({
        projectId: "project-1",
        environmentId: "env-1",
        displayName: "github pat",
        type: GitCredentialType.HTTPS_TOKEN,
        host: "github.com",
        secret: { username: "x-access-token", token: "ghp_secret" },
      }),
    );
    expect(await screen.findByText("Credential registered")).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("does not keep a stored secret in the form once the dialog is reopened", async () => {
    const user = userEvent.setup();
    renderList(createMockApiClients());

    const dialog = await openRegisterDialog(user);
    await user.type(within(dialog).getByLabelText("Name"), "n");
    await user.type(within(dialog).getByLabelText("Host"), "github.com");
    await user.type(within(dialog).getByLabelText("Token"), "ghp_secret");
    await user.click(within(dialog).getByRole("button", { name: "Register credential" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    const reopened = await openRegisterDialog(user);
    expect((within(reopened).getByLabelText("Token") as HTMLInputElement).value).toBe("");
  });

  it("registers an ssh deploy key with its known hosts", async () => {
    const clients = createMockApiClients();
    const user = userEvent.setup();
    renderList(clients);

    const dialog = await openRegisterDialog(user);
    await user.type(within(dialog).getByLabelText("Name"), "deploy key");
    await chooseType(dialog, "SSH deploy key");
    await user.type(within(dialog).getByLabelText("Host"), "git.example.com");
    await user.type(within(dialog).getByLabelText("Private key"), "-----BEGIN OPENSSH PRIVATE KEY-----");
    await user.type(within(dialog).getByLabelText("Known hosts"), "git.example.com ssh-ed25519 AAAA");
    await user.click(within(dialog).getByRole("button", { name: "Register credential" }));

    await waitFor(() =>
      expect(clients.gitCredentialAdmin.createGitCredential).toHaveBeenCalledWith({
        projectId: "project-1",
        environmentId: "env-1",
        displayName: "deploy key",
        type: GitCredentialType.SSH_KEY,
        host: "git.example.com",
        secret: {
          sshPrivateKey: "-----BEGIN OPENSSH PRIVATE KEY-----",
          knownHosts: "git.example.com ssh-ed25519 AAAA",
        },
      }),
    );
  });

  it("keeps the register button disabled until every required field is filled", async () => {
    const user = userEvent.setup();
    renderList(createMockApiClients());

    const dialog = await openRegisterDialog(user);
    const button = within(dialog).getByRole("button", { name: "Register credential" }) as HTMLButtonElement;
    expect(button.disabled).toBe(true);
    await user.type(within(dialog).getByLabelText("Name"), "n");
    await user.type(within(dialog).getByLabelText("Host"), "github.com");
    expect(button.disabled).toBe(true);
    await user.type(within(dialog).getByLabelText("Token"), "t");
    expect(button.disabled).toBe(false);
  });

  it("shows the server's error inside the dialog when registering fails", async () => {
    const clients = createMockApiClients({
      createGitCredential: vi
        .fn()
        .mockRejectedValue(new ConnectError("host must be a lowercase DNS name", Code.InvalidArgument)),
    });
    const user = userEvent.setup();
    renderList(clients);

    const dialog = await openRegisterDialog(user);
    await user.type(within(dialog).getByLabelText("Name"), "n");
    await user.type(within(dialog).getByLabelText("Host"), "GitHub.com");
    await user.type(within(dialog).getByLabelText("Token"), "t");
    await user.click(within(dialog).getByRole("button", { name: "Register credential" }));

    expect(await within(dialog).findByText(/host must be a lowercase DNS name/)).toBeTruthy();
  });

  it("deletes a credential only after its id is typed to confirm", async () => {
    const clients = createMockApiClients({
      listGitCredentials: vi.fn().mockResolvedValue({ gitCredentials: [credential()] }),
    });
    const user = userEvent.setup();
    renderList(clients);

    await chooseRowAction(user, "Delete");
    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "Delete credential" }) as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);
    await user.type(within(dialog).getByLabelText(/Type the credential name/), "github pat");
    await user.click(confirm);

    await waitFor(() =>
      expect(clients.gitCredentialAdmin.deleteGitCredential).toHaveBeenCalledWith({
        projectId: "project-1",
        environmentId: "env-1",
        gitCredentialId: "gcr-aaaaaaaaaa",
      }),
    );
    expect(await screen.findByText("Credential deleted")).toBeTruthy();
  });

  it("explains a refused delete of a credential that is still in use", async () => {
    const clients = createMockApiClients({
      listGitCredentials: vi.fn().mockResolvedValue({ gitCredentials: [credential()] }),
      deleteGitCredential: vi
        .fn()
        .mockRejectedValue(new ConnectError("application: git credential is still in use", Code.FailedPrecondition)),
    });
    const user = userEvent.setup();
    renderList(clients);

    await chooseRowAction(user, "Delete");
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByLabelText(/Type the credential name/), "github pat");
    await user.click(within(dialog).getByRole("button", { name: "Delete credential" }));

    expect(await screen.findByText(/still in use/)).toBeTruthy();
  });

  it("shows an empty state when the environment has no credentials", async () => {
    renderList(createMockApiClients());

    expect(await screen.findByText("No Git credentials yet")).toBeTruthy();
  });

  it("offers a retry when the list fails to load", async () => {
    const list = vi
      .fn()
      .mockRejectedValueOnce(new Error("boom"))
      .mockResolvedValue({ gitCredentials: [credential()] });
    renderList(createMockApiClients({ listGitCredentials: list }));

    await userEvent.setup().click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByText("github pat")).toBeTruthy();
  });

  it("filters the table by the ?q= query param", async () => {
    const clients = createMockApiClients({
      listGitCredentials: vi.fn().mockResolvedValue({
        gitCredentials: [
          credential(),
          credential({ gitCredentialId: "gcr-bbbbbbbbbb", displayName: "deploy key", host: "git.example.com" }),
        ],
      }),
    });
    renderList(clients, "/?q=deploy");

    expect(await screen.findByText("deploy key")).toBeTruthy();
    expect(screen.queryByText("github pat")).toBeNull();
  });

  it("shows when each credential was registered, and sorts by it", async () => {
    const user = userEvent.setup();
    const clients = createMockApiClients({
      listGitCredentials: vi.fn().mockResolvedValue({
        gitCredentials: [
          credential({
            gitCredentialId: "gcr-aaaaaaaaaa",
            displayName: "alpha",
            createTime: { seconds: 1_700_000_000n, nanos: 0 },
          }),
          credential({
            gitCredentialId: "gcr-bbbbbbbbbb",
            displayName: "beta",
            createTime: { seconds: 1_800_000_000n, nanos: 0 },
          }),
        ],
      }),
    });
    renderList(clients);

    const header = await screen.findByRole("columnheader", { name: /Created/ });
    await user.click(within(header).getByRole("button"));
    await user.click(within(header).getByRole("button"));

    const rows = screen.getAllByRole("row").slice(1);
    expect(rows[0].textContent).toContain("beta");
    expect(rows[1].textContent).toContain("alpha");
  });
});
