import type { ApiClients } from "@minerva/api-client";
import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { ConfigRevisionSelect } from "./config-revision-select";

function setup(listConfigRevisions: ReturnType<typeof vi.fn>, value = "", onChange = vi.fn()) {
  const apiClients = { configAdmin: { listConfigRevisions } } as unknown as ApiClients;
  renderFeature(
    <ConfigRevisionSelect
      apiClients={apiClients}
      projectId="project-1"
      environmentId="env-1"
      label="Config"
      value={value}
      onChange={onChange}
    />,
  );
  return { apiClients, onChange };
}

describe("ConfigRevisionSelect", () => {
  it("lists the Environment's revisions, newest revision of each config first, and reports the choice", async () => {
    const list = vi.fn().mockResolvedValue({
      configRevisions: [
        { name: "app-1", configName: "app", revision: 1 },
        { name: "app-2", configName: "app", revision: 2 },
        { name: "db-1", configName: "db", revision: 1 },
      ],
    });
    const { apiClients, onChange } = setup(list);

    const user = userEvent.setup();
    await user.click(screen.getByRole("combobox", { name: "Config" }));
    await screen.findByRole("option", { name: /app-2/ });
    const names = screen.getAllByRole("option").map((o) => o.textContent);
    expect(names[0]).toMatch(/none/i);
    expect(names.indexOf("app-2")).toBeLessThan(names.indexOf("app-1"));
    await user.click(screen.getByRole("option", { name: "app-2" }));

    expect(onChange).toHaveBeenCalledWith("app-2");
    expect(apiClients.configAdmin.listConfigRevisions).toHaveBeenCalledWith({
      projectId: "project-1",
      environmentId: "env-1",
    });
  });

  it("keeps a selected value that is not in the list selectable", async () => {
    setup(vi.fn().mockResolvedValue({ configRevisions: [] }), "gone-7");

    await userEvent.setup().click(screen.getByRole("combobox", { name: "Config" }));
    expect(await screen.findByRole("option", { name: "gone-7" })).toBeTruthy();
  });

  it("reports choosing None as an empty value", async () => {
    const { onChange } = setup(
      vi.fn().mockResolvedValue({ configRevisions: [{ name: "app-1", configName: "app", revision: 1 }] }),
      "app-1",
    );
    const user = userEvent.setup();

    await user.click(screen.getByRole("combobox", { name: "Config" }));
    await user.click(await screen.findByRole("option", { name: "None" }));

    expect(onChange).toHaveBeenCalledWith("");
  });

  it("shows the error when the list fails", async () => {
    setup(vi.fn().mockRejectedValue(new Error("boom")));

    expect(await screen.findByText(/boom/)).toBeTruthy();
  });
});
