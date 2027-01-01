import { initializeI18n } from "@minerva/i18n";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createMemoryRouter, RouterProvider, useLocation } from "react-router-dom";
import { describe, expect, it } from "vitest";
import { UserMenu } from "./user-menu";

initializeI18n();

function Location() {
  return <span data-testid="location">{useLocation().pathname}</span>;
}

function renderMenu(email: string | undefined = "ada@example.com", links?: { label: string; to: string }[]) {
  const router = createMemoryRouter(
    [
      {
        path: "*",
        element: (
          <>
            <UserMenu email={email} links={links} />
            <Location />
          </>
        ),
      },
    ],
    { initialEntries: ["/o"] },
  );
  render(<RouterProvider router={router} />);
}

describe("UserMenu", () => {
  it("shows the signed-in email when the menu opens", async () => {
    const user = userEvent.setup();
    renderMenu();

    await user.click(screen.getByRole("button", { name: "Account" }));

    expect(await screen.findByText("ada@example.com")).toBeTruthy();
  });

  it("still opens, without an email, when the email is unknown", async () => {
    const user = userEvent.setup();
    renderMenu(undefined);

    await user.click(screen.getByRole("button", { name: "Account" }));

    expect(await screen.findByRole("menuitem", { name: "Logout" })).toBeTruthy();
  });

  it("goes to the docs client-side", async () => {
    const user = userEvent.setup();
    renderMenu();

    await user.click(screen.getByRole("button", { name: "Account" }));
    await user.click(await screen.findByRole("menuitem", { name: "Docs" }));

    expect(screen.getByTestId("location").textContent).toBe("/docs");
  });

  it("logs out through the client-side route, not a full page load", async () => {
    // A reload would wipe the in-memory token store before LogoutPage can read
    // the id token Hydra's RP-Initiated Logout needs (ADR-0015).
    const user = userEvent.setup();
    renderMenu();

    await user.click(screen.getByRole("button", { name: "Account" }));
    await user.click(await screen.findByRole("menuitem", { name: "Logout" }));

    expect(screen.getByTestId("location").textContent).toBe("/logout");
  });

  it("offers the source code link AGPL-3.0 section 13 requires", async () => {
    const user = userEvent.setup();
    renderMenu();

    await user.click(screen.getByRole("button", { name: "Account" }));

    const link = await screen.findByRole("menuitem", { name: "Source code" });
    expect(link.getAttribute("href")).toBe("https://github.com/lon9/minerva");
    expect(link.getAttribute("rel")).toContain("noopener");
  });

  it("goes to the app's own pages of the user client-side", async () => {
    const user = userEvent.setup();
    renderMenu("ada@example.com", [{ label: "MCP clients", to: "/account/mcp-clients" }]);

    await user.click(screen.getByRole("button", { name: "Account" }));
    await user.click(await screen.findByRole("menuitem", { name: "MCP clients" }));

    expect(screen.getByTestId("location").textContent).toBe("/account/mcp-clients");
  });
});
