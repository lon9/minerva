import type { ApiClients } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { RepositoryRoutes } from "./repository-routes";

function createMockApiClients(overrides: Record<string, unknown> = {}): ApiClients {
  return {
    registryAdmin: {
      listRepositories: vi.fn().mockResolvedValue({ repositories: ["team/web"] }),
      listTags: vi.fn().mockResolvedValue({ tags: ["v1", "latest"] }),
      deleteRepository: vi.fn().mockResolvedValue({ deletedTagCount: 2 }),
      deleteTag: vi.fn().mockResolvedValue({}),
      ...overrides,
    },
  } as unknown as ApiClients;
}

function renderDetail(apiClients: ApiClients, route = "/o/acme-o1/p/web-p1/registry/team/web") {
  return renderFeature(
    <CurrentProjectProvider projectId="project-1">
      <Routes>
        <Route path="/o/:org/p/:project/registry/*" element={<RepositoryRoutes apiClients={apiClients} />} />
      </Routes>
    </CurrentProjectProvider>,
    { route },
  );
}

describe("RepositoryDetail", () => {
  it("lists the tags of the repository named by the URL, slashes included", async () => {
    const apiClients = createMockApiClients();

    renderDetail(apiClients);

    expect(await screen.findByRole("heading", { name: "team/web", level: 1 })).toBeTruthy();
    expect(await screen.findByText("v1")).toBeTruthy();
    expect(screen.getByText("latest")).toBeTruthy();
    expect(apiClients.registryAdmin.listTags).toHaveBeenCalledWith({
      projectId: "project-1",
      repositoryName: "team/web",
    });
  });

  it("links back to the repository list", async () => {
    renderDetail(createMockApiClients());

    const back = await screen.findByRole("link", { name: /Repositories/ });
    expect(back.getAttribute("href")).toBe("/o/acme-o1/p/web-p1/registry");
  });

  it("shows an empty state when the repository has no tags", async () => {
    renderDetail(createMockApiClients({ listTags: vi.fn().mockResolvedValue({ tags: [] }) }));

    expect(await screen.findByText("No tags")).toBeTruthy();
  });

  it("offers a retry when the tags fail to load", async () => {
    const listTags = vi
      .fn()
      .mockRejectedValueOnce(new Error("boom"))
      .mockResolvedValue({ tags: ["v1"] });
    renderDetail(createMockApiClients({ listTags }));

    await userEvent.setup().click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByText("v1")).toBeTruthy();
  });

  it("deletes a single tag after confirmation", async () => {
    const apiClients = createMockApiClients();
    const user = userEvent.setup();
    renderDetail(apiClients);

    await user.click((await screen.findAllByRole("button", { name: "Delete tag" }))[0]);
    const dialog = await screen.findByRole("alertdialog");
    await user.click(within(dialog).getByRole("button", { name: "Delete tag" }));

    await waitFor(() =>
      expect(apiClients.registryAdmin.deleteTag).toHaveBeenCalledWith({
        projectId: "project-1",
        repositoryName: "team/web",
        tagName: "v1",
      }),
    );
    expect(await screen.findByText("Tag deleted")).toBeTruthy();
  });

  it("deletes the repository after its name is typed and returns to the list", async () => {
    const apiClients = createMockApiClients();
    const user = userEvent.setup();
    renderDetail(apiClients);

    await user.click(await screen.findByRole("button", { name: "Delete repository" }));
    const dialog = await screen.findByRole("alertdialog");
    await user.type(within(dialog).getByLabelText(/Type the repository name/), "team/web");
    await user.click(within(dialog).getByRole("button", { name: "Delete repository" }));

    await waitFor(() =>
      expect(apiClients.registryAdmin.deleteRepository).toHaveBeenCalledWith({
        projectId: "project-1",
        repositoryName: "team/web",
      }),
    );
    await waitFor(() => expect(screen.getByTestId("location").textContent).toBe("/o/acme-o1/p/web-p1/registry"));
  });

  it("surfaces a tag delete failure", async () => {
    const user = userEvent.setup();
    renderDetail(createMockApiClients({ deleteTag: vi.fn().mockRejectedValue(new Error("boom")) }));

    await user.click((await screen.findAllByRole("button", { name: "Delete tag" }))[0]);
    const dialog = await screen.findByRole("alertdialog");
    await user.click(within(dialog).getByRole("button", { name: "Delete tag" }));

    expect(await screen.findByText(/boom/)).toBeTruthy();
  });
});
