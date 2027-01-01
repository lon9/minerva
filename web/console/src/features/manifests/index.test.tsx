import type { ApiClients } from "@minerva/api-client";
import { screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ApiClientsProvider } from "../../lib/api-clients-context";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import ManifestsFeature from ".";

function renderWith(alwaysOnServices: string[]) {
  const clients = {
    projectAdmin: {
      listAvailableServices: vi.fn().mockResolvedValue({ services: [], alwaysOnServices }),
      // The service is always on, so it never has an enablement.
      listEnabledServices: vi.fn().mockResolvedValue({ enabledServices: [] }),
    },
    manifest: { listTemplates: vi.fn().mockResolvedValue({ templates: [] }) },
  } as unknown as ApiClients;
  renderFeature(
    <ApiClientsProvider apiClients={clients}>
      <CurrentProjectProvider projectId="project-1">
        <ManifestsFeature />
      </CurrentProjectProvider>
    </ApiClientsProvider>,
  );
}

describe("manifests screen", () => {
  it("opens without any enablement where the manifest service is installed", async () => {
    renderWith(["iam", "manifest"]);

    expect(await screen.findByRole("textbox")).toBeTruthy();
  });

  it("says it is unavailable where the manifest service is not installed", async () => {
    renderWith(["iam"]);

    expect(await screen.findByRole("status")).toBeTruthy();
    expect(screen.queryByRole("textbox")).toBeNull();
  });
});
