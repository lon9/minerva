import { Code, ConnectError } from "@connectrpc/connect";
import type { ApiClients } from "@minerva/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { FunctionSourceEditor } from "./function-source-editor";

// CodeMirror needs a real layout engine; the editor panel only depends on this contract.
vi.mock("./code-editor", () => ({
  default: ({ value, onChange, ariaLabel }: { value: string; onChange: (v: string) => void; ariaLabel: string }) => (
    <textarea aria-label={ariaLabel} value={value} onChange={(event) => onChange(event.target.value)} />
  ),
}));

const savedSource = {
  functionVersionId: "fnv-1",
  runtime: "python",
  entryPoint: "hello",
  files: [
    { path: "main.py", content: "def hello(request): return 'saved'" },
    { path: "requirements.txt", content: "functions-framework\n" },
  ],
};

function clients(overrides: {
  getFunctionSource?: ReturnType<typeof vi.fn>;
  deployFunction?: ReturnType<typeof vi.fn>;
}): ApiClients {
  return {
    functionAdmin: {
      getFunctionSource: overrides.getFunctionSource ?? vi.fn().mockResolvedValue(savedSource),
      deployFunction: overrides.deployFunction ?? vi.fn().mockResolvedValue({ buildId: "b-1", functionVersionId: "" }),
    },
    configAdmin: {
      listConfigRevisions: vi.fn().mockResolvedValue({
        configRevisions: [{ name: "app-2", configName: "app", revision: 2 }],
      }),
    },
  } as unknown as ApiClients;
}

const noSource = () => vi.fn().mockRejectedValue(new ConnectError("no inline source", Code.FailedPrecondition));

function renderEditor(api: ApiClients, props: { versionId?: string } = {}) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  return render(
    <QueryClientProvider client={queryClient}>
      <FunctionSourceEditor
        apiClients={api}
        projectId="p-1"
        environmentId="env-1"
        functionId="fn-1"
        name="hello"
        versionId={props.versionId}
        onClose={() => undefined}
      />
    </QueryClientProvider>,
  );
}

beforeEach(() => {
  window.localStorage.clear();
});

// The code editor is loaded lazily, so wait for it as well as for the file list.
async function loaded(): Promise<void> {
  await screen.findByRole("button", { name: "main.py" });
  await screen.findByLabelText("File content");
}

describe("FunctionSourceEditor", () => {
  it("starts from the Node.js starter when the function has no inline source yet", async () => {
    renderEditor(clients({ getFunctionSource: noSource() }));

    expect(await screen.findByRole("button", { name: "index.js" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "package.json" })).toBeTruthy();
    expect((screen.getByLabelText("Entry point") as HTMLInputElement).value).toBe("helloHttp");
    expect((screen.getByLabelText("Runtime") as HTMLSelectElement).value).toBe("nodejs");
  });

  it("loads the saved source, runtime and entry point of the running version", async () => {
    renderEditor(clients({}));

    expect(await screen.findByRole("button", { name: "main.py" })).toBeTruthy();
    expect((screen.getByLabelText("Runtime") as HTMLSelectElement).value).toBe("python");
    expect((screen.getByLabelText("Entry point") as HTMLInputElement).value).toBe("hello");
    expect((screen.getByLabelText("File content") as HTMLTextAreaElement).value).toContain("saved");
  });

  it("deploys the edited files as an inline source", async () => {
    const deploy = vi.fn().mockResolvedValue({ buildId: "b-7", functionVersionId: "" });
    renderEditor(clients({ deployFunction: deploy }));
    await loaded();

    fireEvent.change(screen.getByLabelText("File content"), {
      target: { value: "def hello(request): return 'edited'" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save and deploy" }));

    expect(await screen.findByText(/Build b-7 started/)).toBeTruthy();
    expect(deploy).toHaveBeenCalledWith({
      projectId: "p-1",
      environmentId: "env-1",
      functionId: "fn-1",
      runtime: "python",
      entryPoint: "hello",
      container: { env: [] },
      configRef: "",
      source: {
        source: {
          case: "inline",
          value: {
            files: [
              { path: "main.py", content: "def hello(request): return 'edited'" },
              { path: "requirements.txt", content: "functions-framework\n" },
            ],
          },
        },
      },
    });
  });

  it("deploys with literal environment variables and the chosen config revision", async () => {
    const deploy = vi.fn().mockResolvedValue({ buildId: "b-8", functionVersionId: "" });
    renderEditor(clients({ deployFunction: deploy }));
    await loaded();

    fireEvent.change(screen.getByLabelText("Environment variables"), { target: { value: "LOG_LEVEL=debug" } });
    await userEvent.click(screen.getByRole("combobox", { name: "Config" }));
    await userEvent.click(await screen.findByRole("option", { name: "app-2" }));
    fireEvent.click(screen.getByRole("button", { name: "Save and deploy" }));

    expect(await screen.findByText(/Build b-8 started/)).toBeTruthy();
    expect(deploy).toHaveBeenCalledWith(
      expect.objectContaining({ container: { env: [{ name: "LOG_LEVEL", value: "debug" }] }, configRef: "app-2" }),
    );
  });

  it("rejects a malformed environment variable line before deploying", async () => {
    const deploy = vi.fn();
    renderEditor(clients({ deployFunction: deploy }));
    await loaded();

    fireEvent.change(screen.getByLabelText("Environment variables"), { target: { value: "NOEQ" } });
    fireEvent.click(screen.getByRole("button", { name: "Save and deploy" }));

    expect(await screen.findByText(/Environment variables: line 1/)).toBeTruthy();
    expect(deploy).not.toHaveBeenCalled();
  });

  it("adds a file and counts it against the limits", async () => {
    renderEditor(clients({}));
    await loaded();
    expect(screen.getByText(/2\/16 files/)).toBeTruthy();

    fireEvent.change(screen.getByLabelText("New file path"), { target: { value: "lib/util.py" } });
    fireEvent.click(screen.getByRole("button", { name: "Add file" }));

    expect(screen.getByRole("button", { name: "lib/util.py" })).toBeTruthy();
    expect(screen.getByText(/3\/16 files/)).toBeTruthy();
  });

  it("deletes the selected file", async () => {
    renderEditor(clients({}));
    await loaded();

    fireEvent.click(screen.getByRole("button", { name: "requirements.txt" }));
    fireEvent.click(screen.getByRole("button", { name: "Delete file" }));

    expect(screen.queryByRole("button", { name: "requirements.txt" })).toBeNull();
  });

  it("blocks the deploy and says why when a path would escape the source tree", async () => {
    const deploy = vi.fn();
    renderEditor(clients({ deployFunction: deploy }));
    await loaded();

    fireEvent.change(screen.getByLabelText("File path"), { target: { value: "../main.py" } });

    expect(within(screen.getByRole("alert")).getByText(/\.\.\/main\.py/)).toBeTruthy();
    const button = screen.getByRole("button", { name: "Save and deploy" }) as HTMLButtonElement;
    expect(button.disabled).toBe(true);
    fireEvent.click(button);
    expect(deploy).not.toHaveBeenCalled();
  });

  it("needs an entry point", async () => {
    renderEditor(clients({}));
    await loaded();

    fireEvent.change(screen.getByLabelText("Entry point"), { target: { value: "" } });

    expect((screen.getByRole("button", { name: "Save and deploy" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("warns that the source is not a place for secrets", async () => {
    renderEditor(clients({}));
    await loaded();

    expect(screen.getByText(/do not put secrets/i)).toBeTruthy();
  });

  it("keeps an unsent draft in this browser and restores it", async () => {
    const first = renderEditor(clients({}));
    await loaded();
    fireEvent.change(screen.getByLabelText("File content"), { target: { value: "# unsent draft" } });
    first.unmount();

    renderEditor(clients({}));

    await loaded();
    await waitFor(() =>
      expect((screen.getByLabelText("File content") as HTMLTextAreaElement).value).toBe("# unsent draft"),
    );
  });

  it("forgets the draft once the deploy was accepted", async () => {
    const first = renderEditor(clients({}));
    await loaded();
    fireEvent.change(screen.getByLabelText("File content"), { target: { value: "# sent" } });
    fireEvent.click(screen.getByRole("button", { name: "Save and deploy" }));
    await screen.findByText(/Build b-1 started/);
    first.unmount();

    renderEditor(clients({}));

    await loaded();
    expect((screen.getByLabelText("File content") as HTMLTextAreaElement).value).toContain("saved");
  });

  it("shows an older version read from the server, without applying the local draft", async () => {
    const get = vi.fn().mockResolvedValue({ ...savedSource, functionVersionId: "fnv-0" });
    window.localStorage.setItem(
      "minerva.function-source-draft.fn-1",
      JSON.stringify({ runtime: "python", entryPoint: "x", files: [{ path: "draft.py", content: "" }] }),
    );
    renderEditor(clients({ getFunctionSource: get }), { versionId: "fnv-0" });

    expect(await screen.findByRole("button", { name: "main.py" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "draft.py" })).toBeNull();
    expect(get).toHaveBeenCalledWith({
      projectId: "p-1",
      environmentId: "env-1",
      functionId: "fn-1",
      functionVersionId: "fnv-0",
    });
    expect(screen.getByText(/version fnv-0/i)).toBeTruthy();
  });

  it("shows the server's error when the deploy is refused", async () => {
    const deploy = vi.fn().mockRejectedValue(new ConnectError("source is too large", Code.InvalidArgument));
    renderEditor(clients({ deployFunction: deploy }));
    await loaded();

    fireEvent.click(screen.getByRole("button", { name: "Save and deploy" }));

    expect(await screen.findByText(/source is too large/)).toBeTruthy();
  });

  it("shows other load failures instead of silently offering a starter", async () => {
    renderEditor(clients({ getFunctionSource: vi.fn().mockRejectedValue(new ConnectError("boom", Code.Internal)) }));

    const alert = await screen.findByText(/boom/);
    expect(alert).toBeTruthy();
    expect(within(document.body).queryByRole("button", { name: "index.js" })).toBeNull();
  });
});
