import { Code, ConnectError } from "@connectrpc/connect";
import type { ApiClients } from "@minerva/api-client";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { renderFeature } from "../../test/render-feature";
import { McpClientList } from "./mcp-clients";

const client = { clientId: "c-1", name: "Agent A" };

function mockClients(listMcpClients = vi.fn().mockResolvedValue({ mcpClients: [client] })) {
  return {
    iamAdmin: { listMcpClients, deleteMcpClient: vi.fn().mockResolvedValue({}) },
  } as unknown as ApiClients;
}

describe("McpClientList", () => {
  it("lists the clients and says their names are unverified", async () => {
    renderFeature(<McpClientList apiClients={mockClients()} />);

    expect(await screen.findByText("Agent A")).toBeTruthy();
    expect(screen.getByText(/nobody has checked/)).toBeTruthy();
  });

  it("shows an empty state when there are none", async () => {
    renderFeature(<McpClientList apiClients={mockClients(vi.fn().mockResolvedValue({ mcpClients: [] }))} />);

    expect(await screen.findByText("No MCP clients yet")).toBeTruthy();
  });

  it("shows a retryable error when the list fails to load", async () => {
    const list = vi.fn().mockRejectedValue(new ConnectError("down", Code.Unavailable));

    renderFeature(<McpClientList apiClients={mockClients(list)} />);

    expect(await screen.findByText("Could not load MCP clients")).toBeTruthy();
  });

  it("removes a client only after confirmation", async () => {
    const user = userEvent.setup();
    const clients = mockClients();
    renderFeature(<McpClientList apiClients={clients} />);

    await user.click(await screen.findByRole("button", { name: "Remove Agent A" }));
    expect(clients.iamAdmin.deleteMcpClient).not.toHaveBeenCalled();
    const dialog = await screen.findByRole("alertdialog");
    await user.click(within(dialog).getByRole("button", { name: "Remove" }));

    await waitFor(() => expect(clients.iamAdmin.deleteMcpClient).toHaveBeenCalledWith({ clientId: "c-1" }));
  });
});
