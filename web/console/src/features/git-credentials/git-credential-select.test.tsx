import { type ApiClients, GitCredentialType } from "@minerva/api-client";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { GitCredentialSelect } from "./git-credential-select";

const CREDENTIALS = [
  { gitCredentialId: "gcr-a", displayName: "pat", type: GitCredentialType.HTTPS_TOKEN, host: "github.com" },
  {
    gitCredentialId: "gcr-b",
    displayName: "acme web",
    type: GitCredentialType.GITHUB_APP,
    host: "github.com",
    githubRepository: { repositoryFullName: "acme/web" },
  },
];

function setup(listGitCredentials: ReturnType<typeof vi.fn>, value = "", onChange = vi.fn()) {
  const apiClients = { gitCredentialAdmin: { listGitCredentials } } as unknown as ApiClients;
  renderFeature(
    <GitCredentialSelect
      apiClients={apiClients}
      projectId="project-1"
      environmentId="env-1"
      label="Git credential"
      value={value}
      onChange={onChange}
    />,
  );
  return { apiClients, onChange };
}

describe("GitCredentialSelect", () => {
  it("describes each credential by name, type and target, and reports the choice", async () => {
    const { apiClients, onChange } = setup(vi.fn().mockResolvedValue({ gitCredentials: CREDENTIALS }));
    const user = userEvent.setup();

    await user.click(screen.getByRole("combobox", { name: "Git credential" }));
    expect(await screen.findByRole("option", { name: "pat (HTTPS token, github.com)" })).toBeTruthy();
    await user.click(screen.getByRole("option", { name: "acme web (GitHub App, acme/web)" }));

    expect(onChange).toHaveBeenCalledWith("gcr-b");
    expect(apiClients.gitCredentialAdmin.listGitCredentials).toHaveBeenCalledWith({
      projectId: "project-1",
      environmentId: "env-1",
    });
  });

  it("reports choosing the public-repository option as an empty value", async () => {
    const { onChange } = setup(vi.fn().mockResolvedValue({ gitCredentials: CREDENTIALS }), "gcr-a");
    const user = userEvent.setup();

    await user.click(screen.getByRole("combobox", { name: "Git credential" }));
    await user.click(await screen.findByRole("option", { name: "None (public repository)" }));

    expect(onChange).toHaveBeenCalledWith("");
  });

  it("keeps a selected value that is not in the list selectable", async () => {
    setup(vi.fn().mockResolvedValue({ gitCredentials: [] }), "gcr-gone");

    await userEvent.setup().click(screen.getByRole("combobox", { name: "Git credential" }));

    expect(await screen.findByRole("option", { name: "gcr-gone" })).toBeTruthy();
  });

  it("shows the error when the list fails", async () => {
    setup(vi.fn().mockRejectedValue(new Error("boom")));

    expect(await screen.findByText(/boom/)).toBeTruthy();
  });
});
