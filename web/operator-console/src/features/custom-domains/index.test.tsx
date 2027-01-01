import { Code, ConnectError } from "@connectrpc/connect";
import { ResourcePhase } from "@minerva/api-client";
import { useAuth } from "@minerva/auth";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { renderFeature as renderInShell } from "../../test/render-feature";
import CustomDomainsFeature from "./index";

vi.mock("@minerva/auth", () => ({ useAuth: vi.fn() }));
vi.mock("../../lib/operator-api-clients", () => ({ buildOperatorApiClients: vi.fn() }));

const domain = (overrides: Record<string, unknown> = {}) => ({
  customDomainId: "dom-1",
  projectId: "p-1",
  environmentId: "e-1",
  target: { case: "applicationId", value: "a-1" },
  hostname: "www.example.com",
  status: { phase: ResourcePhase.AVAILABLE, reason: "Active", message: "" },
  ...overrides,
});

const blocked = (hostname: string, reason: string) => ({ hostname, reason });

function renderFeature(routingPlatform: Record<string, unknown> = {}, route = "/") {
  const api = {
    listAllCustomDomains: vi.fn().mockResolvedValue({ customDomains: [domain()], nextPageToken: "" }),
    forceReleaseCustomDomain: vi
      .fn()
      .mockResolvedValue(domain({ status: { phase: ResourcePhase.STOPPED, reason: "Released", message: "" } })),
    listBlockedHostnames: vi.fn().mockResolvedValue({ blockedHostnames: [blocked("bad.example.com", "phishing")] }),
    blockHostname: vi.fn().mockResolvedValue(blocked("evil.example.com", "abuse")),
    unblockHostname: vi.fn().mockResolvedValue({}),
    ...routingPlatform,
  };
  vi.mocked(useAuth).mockReturnValue({} as any);
  vi.mocked(buildOperatorApiClients).mockReturnValue({ routingPlatform: api } as any);
  renderInShell(<CustomDomainsFeature />, { route });
  return api;
}

describe("CustomDomainsFeature", () => {
  it("lists domains across projects with their owner and state", async () => {
    renderFeature();

    expect(await screen.findByText("www.example.com")).toBeTruthy();
    const row = screen.getByText("www.example.com").closest("tr") as HTMLElement;
    expect(within(row).getByText("p-1")).toBeTruthy();
    expect(within(row).getByText("Active")).toBeTruthy();
  });

  it("filters the list by hostname, project and state, and keeps the filters in the URL", async () => {
    const user = userEvent.setup();
    const api = renderFeature();
    await screen.findByText("www.example.com");

    await user.type(screen.getByLabelText(/^hostname$/i), "www.example.com");
    await user.type(screen.getByLabelText(/project id/i), "p-1");
    await user.click(screen.getByRole("combobox", { name: "State" }));
    await user.click(await screen.findByRole("option", { name: "Failed" }));
    await user.click(screen.getByRole("button", { name: /search/i }));

    await waitFor(() =>
      expect(api.listAllCustomDomains).toHaveBeenLastCalledWith(
        expect.objectContaining({ hostname: "www.example.com", projectId: "p-1", state: "FAILED" }),
      ),
    );
    expect(screen.getByTestId("location").textContent).toBe("/?hostname=www.example.com&projectId=p-1&state=FAILED");
  });

  it("opens a shared link with its filters applied", async () => {
    const api = renderFeature({}, "/?hostname=a.example.com&state=ACTIVE");

    await waitFor(() =>
      expect(api.listAllCustomDomains).toHaveBeenCalledWith(
        expect.objectContaining({ hostname: "a.example.com", projectId: "", state: "ACTIVE" }),
      ),
    );
    expect((screen.getByLabelText(/^hostname$/i) as HTMLInputElement).value).toBe("a.example.com");
  });

  it("loads the next page when the server returns a page token", async () => {
    const user = userEvent.setup();
    const listAllCustomDomains = vi
      .fn()
      .mockResolvedValueOnce({ customDomains: [domain()], nextPageToken: "t2" })
      .mockResolvedValueOnce({
        customDomains: [domain({ customDomainId: "dom-2", hostname: "b.example.com" })],
        nextPageToken: "",
      });
    renderFeature({ listAllCustomDomains });

    await user.click(await screen.findByRole("button", { name: /load more/i }));

    expect(await screen.findByText("b.example.com")).toBeTruthy();
    expect(listAllCustomDomains).toHaveBeenLastCalledWith(expect.objectContaining({ pageToken: "t2" }));
  });

  it("shows a retryable error instead of an empty state when listing fails", async () => {
    const list = vi
      .fn()
      .mockRejectedValueOnce(new ConnectError("boom", Code.Unavailable))
      .mockResolvedValue({ customDomains: [domain()], nextPageToken: "" });
    renderFeature({ listAllCustomDomains: list });

    expect(await screen.findByText("Could not load custom domains")).toBeTruthy();
    expect(screen.queryByText(/no custom domains/i)).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Retry" }));

    expect(await screen.findByText("www.example.com")).toBeTruthy();
  });

  it("shows a retryable error when the blocklist cannot be loaded", async () => {
    renderFeature({ listBlockedHostnames: vi.fn().mockRejectedValue(new ConnectError("boom", Code.Unavailable)) });

    expect(await screen.findByText("Could not load blocked hostnames")).toBeTruthy();
    expect(screen.queryByText("No blocked hostnames")).toBeNull();
  });

  it("requires a reason before force-releasing a domain", async () => {
    const user = userEvent.setup();
    const api = renderFeature();

    await user.click(await screen.findByRole("button", { name: /force release/i }));
    const dialog = await screen.findByRole("dialog");
    const confirm = within(dialog).getByRole("button", { name: /confirm release/i }) as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);

    await user.type(within(dialog).getByLabelText(/^reason$/i), "court order");
    await user.click(confirm);

    await waitFor(() =>
      expect(api.forceReleaseCustomDomain).toHaveBeenCalledWith(
        expect.objectContaining({ customDomainId: "dom-1", reason: "court order" }),
      ),
    );
    expect(await screen.findByText("Released www.example.com")).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("shows a failed release inside the dialog and keeps it open", async () => {
    const user = userEvent.setup();
    renderFeature({
      forceReleaseCustomDomain: vi
        .fn()
        .mockRejectedValue(new ConnectError("already released", Code.FailedPrecondition)),
    });

    await user.click(await screen.findByRole("button", { name: /force release/i }));
    const dialog = await screen.findByRole("dialog");
    await user.type(within(dialog).getByLabelText(/^reason$/i), "court order");
    await user.click(within(dialog).getByRole("button", { name: /confirm release/i }));

    expect(await within(dialog).findByText(/already released/)).toBeTruthy();
  });

  it("starts each release with an empty reason", async () => {
    const user = userEvent.setup();
    renderFeature();
    await user.click(await screen.findByRole("button", { name: /force release/i }));
    await user.type(await screen.findByLabelText(/^reason$/i), "first");
    await user.keyboard("{Escape}");

    await user.click(screen.getByRole("button", { name: /force release/i }));

    expect(((await screen.findByLabelText(/^reason$/i)) as HTMLInputElement).value).toBe("");
  });

  it("does not offer force release for a domain that is already released", async () => {
    renderFeature({
      listAllCustomDomains: vi.fn().mockResolvedValue({
        customDomains: [domain({ status: { phase: ResourcePhase.STOPPED, reason: "Released", message: "" } })],
      }),
    });

    await screen.findByText("www.example.com");
    expect(screen.queryByRole("button", { name: /force release/i })).toBeNull();
  });

  it("lists blocked hostnames and unblocks one", async () => {
    const user = userEvent.setup();
    const api = renderFeature();

    const row = (await screen.findByText("bad.example.com")).closest("tr") as HTMLElement;
    expect(within(row).getByText("phishing")).toBeTruthy();
    await user.click(within(row).getByRole("button", { name: /unblock/i }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Unblock" }));

    await waitFor(() =>
      expect(api.unblockHostname).toHaveBeenCalledWith(expect.objectContaining({ hostname: "bad.example.com" })),
    );
  });

  it("blocks a hostname with a reason", async () => {
    const user = userEvent.setup();
    const api = renderFeature();
    await screen.findByText("bad.example.com");

    await user.type(screen.getByLabelText(/hostname to block/i), "evil.example.com");
    await user.type(screen.getByLabelText(/block reason/i), "abuse");
    await user.click(screen.getByRole("button", { name: /^block$/i }));

    await waitFor(() =>
      expect(api.blockHostname).toHaveBeenCalledWith(
        expect.objectContaining({ hostname: "evil.example.com", reason: "abuse" }),
      ),
    );
    expect(await screen.findByText("Blocked evil.example.com")).toBeTruthy();
    await waitFor(() => expect((screen.getByLabelText(/hostname to block/i) as HTMLInputElement).value).toBe(""));
  });
});
