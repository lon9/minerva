import type { ApiClients } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { RepositoryList } from "./repository-list";

function createMockApiClients(overrides: Record<string, unknown> = {}): ApiClients {
  return {
    registryAdmin: {
      listRepositories: vi.fn().mockResolvedValue({ repositories: ["api", "team/web"] }),
      deleteRepository: vi.fn().mockResolvedValue({ deletedTagCount: 0 }),
      ...overrides,
    },
  } as unknown as ApiClients;
}

function renderList(apiClients: ApiClients, search = "") {
  return renderFeature(
    <CurrentProjectProvider projectId="project-1">
      <Routes>
        <Route path="/o/:org/p/:project/registry" element={<RepositoryList apiClients={apiClients} />} />
      </Routes>
    </CurrentProjectProvider>,
    { route: `/o/acme-o1/p/web-p1/registry${search}` },
  );
}

async function chooseRowAction(user: ReturnType<typeof userEvent.setup>, item: string): Promise<void> {
  await user.click((await screen.findAllByRole("button", { name: /^Actions for / }))[0]);
  await user.click(await screen.findByRole("menuitem", { name: item }));
}

describe("RepositoryList", () => {
  it("lists the project's repositories, each linking to its tags", async () => {
    const apiClients = createMockApiClients();

    renderList(apiClients);

    const link = await screen.findByRole("link", { name: "team/web" });
    expect(link.getAttribute("href")).toBe("/o/acme-o1/p/web-p1/registry/team/web");
    expect(screen.getByRole("link", { name: "api" })).toBeTruthy();
    expect(apiClients.registryAdmin.listRepositories).toHaveBeenCalledWith({ projectId: "project-1" });
  });

  it("shows an empty state when the project has no repositories", async () => {
    renderList(createMockApiClients({ listRepositories: vi.fn().mockResolvedValue({ repositories: [] }) }));

    expect(await screen.findByText("No repositories yet")).toBeTruthy();
  });

  it("offers a retry when the list fails to load", async () => {
    const list = vi
      .fn()
      .mockRejectedValueOnce(new Error("boom"))
      .mockResolvedValue({ repositories: ["api"] });
    renderList(createMockApiClients({ listRepositories: list }));

    await userEvent.setup().click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByText("api")).toBeTruthy();
  });

  it("filters the table by the ?q= query param", async () => {
    renderList(createMockApiClients(), "?q=team");

    expect(await screen.findByText("team/web")).toBeTruthy();
    expect(screen.queryByText("api")).toBeNull();
  });

  it("deletes a repository only after its name is typed", async () => {
    const apiClients = createMockApiClients();
    const user = userEvent.setup();
    renderList(apiClients);

    await chooseRowAction(user, "Delete");
    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "Delete repository" }) as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);
    await user.type(within(dialog).getByLabelText(/Type the repository name/), "api");
    await user.click(confirm);

    await waitFor(() =>
      expect(apiClients.registryAdmin.deleteRepository).toHaveBeenCalledWith({
        projectId: "project-1",
        repositoryName: "api",
      }),
    );
    expect(await screen.findByText("Repository deleted")).toBeTruthy();
  });

  it("surfaces a delete failure", async () => {
    const user = userEvent.setup();
    renderList(createMockApiClients({ deleteRepository: vi.fn().mockRejectedValue(new Error("boom")) }));

    await chooseRowAction(user, "Delete");
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByLabelText(/Type the repository name/), "api");
    await user.click(within(dialog).getByRole("button", { name: "Delete repository" }));

    expect(await screen.findByText(/boom/)).toBeTruthy();
  });
});
