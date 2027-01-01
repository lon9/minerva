import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { renderFeature } from "../../test/render-feature";
import { ObjectBrowser, type ObjectStore } from "./object-browser";

const ROOT = "/o/acme-o1/p/web-p1/storage/assets";

function createStore(overrides: Partial<ObjectStore> = {}): ObjectStore {
  return {
    list: vi.fn().mockResolvedValue({ folders: [], objects: [] }),
    downloadUrl: vi.fn().mockResolvedValue("https://s3.example.com/signed"),
    upload: vi.fn().mockResolvedValue(undefined),
    remove: vi.fn().mockResolvedValue(undefined),
    ...overrides,
  };
}

function renderBrowser(store: ObjectStore, route = ROOT) {
  return renderFeature(
    <CurrentProjectProvider projectId="project-1">
      <Routes>
        <Route
          path="/o/:org/p/:project/storage/:bucket/*"
          element={<ObjectBrowser bucketName="assets" store={store} />}
        />
      </Routes>
    </CurrentProjectProvider>,
    { route },
  );
}

const objectsAt = (...keys: string[]) => ({ folders: [], objects: keys.map((key) => ({ key, size: 1 })) });

describe("ObjectBrowser", () => {
  beforeEach(() => {
    window.localStorage.clear();
  });
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("lists the folders and objects at the bucket root", async () => {
    const store = createStore({
      list: vi.fn().mockResolvedValue({
        folders: ["docs/"],
        objects: [{ key: "top.txt", size: 2048, lastModified: new Date("2026-10-07T00:00:00Z") }],
      }),
    });

    renderBrowser(store);

    expect(await screen.findByText("docs/")).toBeTruthy();
    expect(screen.getByText("top.txt")).toBeTruthy();
    expect(screen.getByText("2.0 KiB")).toBeTruthy();
    expect(store.list).toHaveBeenCalledWith("", undefined);
  });

  it("browses the folder named by the URL", async () => {
    const store = createStore({ list: vi.fn().mockResolvedValue(objectsAt("docs/2026/a.txt")) });

    renderBrowser(store, `${ROOT}/docs/2026`);

    expect(await screen.findByText("a.txt")).toBeTruthy();
    expect(store.list).toHaveBeenCalledWith("docs/2026/", undefined);
  });

  it("opens a folder by link, so the folder is in the URL", async () => {
    const user = userEvent.setup();
    const list = vi
      .fn()
      .mockImplementation(async (prefix: string) =>
        prefix === "" ? { folders: ["docs/"], objects: [] } : objectsAt("docs/a.txt"),
      );
    renderBrowser(createStore({ list }));

    const link = await screen.findByRole("link", { name: "docs/" });
    expect(link.getAttribute("href")).toBe(`${ROOT}/docs`);
    await user.click(link);

    expect(await screen.findByText("a.txt")).toBeTruthy();
    expect(list).toHaveBeenLastCalledWith("docs/", undefined);
    expect(screen.getByTestId("location").textContent).toBe(`${ROOT}/docs`);
  });

  it("encodes folder names that need it", async () => {
    const list = vi.fn().mockResolvedValue({ folders: ["my docs/"], objects: [] });
    renderBrowser(createStore({ list }));

    const link = await screen.findByRole("link", { name: "my docs/" });

    expect(link.getAttribute("href")).toBe(`${ROOT}/my%20docs`);
  });

  it("offers a breadcrumb back to every parent folder", async () => {
    renderBrowser(createStore(), `${ROOT}/docs/2026`);

    const nav = await screen.findByRole("navigation", { name: "Folder" });

    expect(within(nav).getByRole("link", { name: "root" }).getAttribute("href")).toBe(ROOT);
    expect(within(nav).getByRole("link", { name: "docs" }).getAttribute("href")).toBe(`${ROOT}/docs`);
    expect(within(nav).getByText("2026")).toBeTruthy();
  });

  it("links back to the bucket list", async () => {
    renderBrowser(createStore());

    const back = await screen.findByRole("link", { name: /Buckets/ });

    expect(back.getAttribute("href")).toBe("/o/acme-o1/p/web-p1/storage");
  });

  it("loads the next page when the listing is truncated", async () => {
    const user = userEvent.setup();
    const list = vi
      .fn()
      .mockResolvedValueOnce({ folders: [], objects: [{ key: "a.txt", size: 1 }], nextToken: "tok" })
      .mockResolvedValueOnce(objectsAt("b.txt"));
    renderBrowser(createStore({ list }));

    await user.click(await screen.findByRole("button", { name: /load more/i }));

    expect(await screen.findByText("b.txt")).toBeTruthy();
    expect(screen.getByText("a.txt")).toBeTruthy();
    expect(list).toHaveBeenLastCalledWith("", "tok");
  });

  it("downloads through a freshly signed URL", async () => {
    const user = userEvent.setup();
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      expect(this.href).toBe("https://s3.example.com/signed");
    });
    const store = createStore({ list: vi.fn().mockResolvedValue(objectsAt("top.txt")) });
    renderBrowser(store);

    await user.click(await screen.findByRole("button", { name: /download top\.txt/i }));

    await waitFor(() => expect(click).toHaveBeenCalledTimes(1));
    expect(store.downloadUrl).toHaveBeenCalledWith("top.txt");
  });

  it("deletes an object only after confirmation and then refreshes", async () => {
    const user = userEvent.setup();
    const list = vi.fn().mockResolvedValueOnce(objectsAt("top.txt")).mockResolvedValueOnce(objectsAt());
    const store = createStore({ list });
    renderBrowser(store);

    await user.click(await screen.findByRole("button", { name: /delete top\.txt/i }));
    const dialog = await screen.findByRole("alertdialog");
    expect(store.remove).not.toHaveBeenCalled();
    await user.click(within(dialog).getByRole("button", { name: "Delete object" }));

    await waitFor(() => expect(store.remove).toHaveBeenCalledWith("top.txt"));
    await waitFor(() => expect(screen.queryByText("top.txt")).toBeNull());
    expect(await screen.findByText("Object deleted")).toBeTruthy();
  });

  it("keeps the object when the delete confirmation is cancelled", async () => {
    const user = userEvent.setup();
    const store = createStore({ list: vi.fn().mockResolvedValue(objectsAt("top.txt")) });
    renderBrowser(store);

    await user.click(await screen.findByRole("button", { name: /delete top\.txt/i }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Cancel" }));

    expect(store.remove).not.toHaveBeenCalled();
    expect(screen.getByText("top.txt")).toBeTruthy();
  });

  it("explains that deleting keeps the previous versions", async () => {
    const user = userEvent.setup();
    renderBrowser(createStore({ list: vi.fn().mockResolvedValue(objectsAt("top.txt")) }));

    await user.click(await screen.findByRole("button", { name: /delete top\.txt/i }));

    expect(within(await screen.findByRole("alertdialog")).getByText(/earlier versions/i)).toBeTruthy();
  });

  it("uploads chosen files under the current folder and refreshes the listing", async () => {
    const user = userEvent.setup();
    const list = vi.fn().mockResolvedValueOnce(objectsAt()).mockResolvedValueOnce(objectsAt("docs/new.txt"));
    const store = createStore({ list });
    renderBrowser(store, `${ROOT}/docs`);
    await screen.findByText("No objects here yet");

    const file = new File(["abc"], "new.txt", { type: "text/plain" });
    await user.upload(screen.getByLabelText(/upload files/i), file);

    await waitFor(() => expect(store.upload).toHaveBeenCalledWith("docs/new.txt", file, expect.any(Function)));
    expect(await screen.findByText("new.txt")).toBeTruthy();
  });

  it("shows an upload failure without losing the listing", async () => {
    const user = userEvent.setup();
    const store = createStore({
      list: vi.fn().mockResolvedValue(objectsAt("top.txt")),
      upload: vi.fn().mockRejectedValue(new Error("AccessDenied")),
    });
    renderBrowser(store);
    await screen.findByText("top.txt");

    await user.upload(screen.getByLabelText(/upload files/i), new File(["x"], "x.txt"));

    expect(await screen.findByText(/AccessDenied/)).toBeTruthy();
    expect(screen.getByText("top.txt")).toBeTruthy();
  });

  it("offers a retry when the listing cannot be read", async () => {
    const user = userEvent.setup();
    const list = vi.fn().mockRejectedValueOnce(new Error("permission denied")).mockResolvedValue(objectsAt("top.txt"));
    renderBrowser(createStore({ list }));

    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("Could not load objects")).toBeTruthy();
    await user.click(within(alert).getByRole("button", { name: "Retry" }));

    expect(await screen.findByText("top.txt")).toBeTruthy();
  });

  it("says when a folder is empty", async () => {
    renderBrowser(createStore());

    expect(await screen.findByText("No objects here yet")).toBeTruthy();
  });

  it("filters the listed names through the URL", async () => {
    const user = userEvent.setup();
    const store = createStore({ list: vi.fn().mockResolvedValue(objectsAt("a.txt", "b.txt")) });
    renderBrowser(store);
    await screen.findByText("a.txt");

    await user.type(screen.getByRole("searchbox", { name: "Filter objects" }), "b.");

    expect(screen.queryByText("a.txt")).toBeNull();
    expect(screen.getByText("b.txt")).toBeTruthy();
    expect(screen.getByTestId("location").textContent).toContain("q=b.");
  });
});
