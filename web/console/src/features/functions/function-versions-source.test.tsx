import { type ApiClients, ResourcePhase } from "@minerva/api-client";
import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { FunctionVersions } from "./function-versions";

vi.mock("./code-editor", () => ({
  default: ({ value, ariaLabel }: { value: string; ariaLabel: string }) => (
    <textarea aria-label={ariaLabel} value={value} readOnly />
  ),
}));
vi.mock("../../lib/live-refetch", () => ({ useLiveRefetch: () => undefined }));

function renderVersions(getFunctionSource: ReturnType<typeof vi.fn>) {
  const apiClients = {
    functionAdmin: {
      listFunctionVersions: vi.fn().mockResolvedValue({
        versions: [
          {
            functionVersionId: "fnv-2",
            buildId: "b-2",
            status: { phase: ResourcePhase.AVAILABLE, reason: "Ready", message: "" },
          },
          {
            functionVersionId: "fnv-1",
            buildId: "b-1",
            status: { phase: ResourcePhase.STOPPED, reason: "Superseded", message: "" },
          },
        ],
      }),
      getFunctionSource,
    },
  } as unknown as ApiClients;
  return renderFeature(
    <FunctionVersions
      apiClients={apiClients}
      projectId="p-1"
      environmentId="env-1"
      functionId="fn-1"
      name="hello"
      activeVersionRef="fnv-2"
    />,
  );
}

const source = (functionVersionId: string) => ({
  functionVersionId,
  runtime: "nodejs",
  entryPoint: "hello",
  files: [{ path: "index.js", content: `// ${functionVersionId}` }],
});

describe("FunctionVersions source editing", () => {
  it("opens the editor on the running version from Edit source", async () => {
    const get = vi.fn().mockResolvedValue(source("fnv-2"));
    renderVersions(get);

    fireEvent.click(await screen.findByRole("button", { name: "Edit source" }));

    expect(await screen.findByRole("button", { name: "index.js" })).toBeTruthy();
    expect(get).toHaveBeenCalledWith(expect.objectContaining({ functionId: "fn-1", functionVersionId: "" }));
  });

  it("opens the code of an older version from its own row", async () => {
    const get = vi.fn().mockResolvedValue(source("fnv-1"));
    renderVersions(get);

    fireEvent.click(await screen.findByRole("button", { name: "View source of fnv-1" }));

    expect(await screen.findByText(/Showing version fnv-1/)).toBeTruthy();
    expect(get).toHaveBeenCalledWith(expect.objectContaining({ functionVersionId: "fnv-1" }));
  });

  it("closes the editor again", async () => {
    renderVersions(vi.fn().mockResolvedValue(source("fnv-2")));
    fireEvent.click(await screen.findByRole("button", { name: "Edit source" }));
    await screen.findByRole("button", { name: "index.js" });

    fireEvent.click(screen.getByRole("button", { name: "Close" }));

    expect(screen.queryByRole("button", { name: "index.js" })).toBeNull();
  });
});
