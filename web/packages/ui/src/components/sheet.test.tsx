import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { axe } from "vitest-axe";
import { Sheet } from "./sheet";

describe("Sheet", () => {
  it("renders nothing while closed", () => {
    render(
      <Sheet open={false} onOpenChange={() => {}} title="Menu" closeLabel="Close menu">
        <a href="/x">Home</a>
      </Sheet>,
    );

    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("shows its content as a named dialog when open", () => {
    render(
      <Sheet open onOpenChange={() => {}} title="Menu" closeLabel="Close menu">
        <a href="/x">Home</a>
      </Sheet>,
    );

    expect(screen.getByRole("dialog", { name: "Menu" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "Home" })).toBeTruthy();
  });

  it("asks to close from the close button and from Escape", async () => {
    const user = userEvent.setup();
    const onOpenChange = vi.fn();
    render(
      <Sheet open onOpenChange={onOpenChange} title="Menu" closeLabel="Close menu">
        <a href="/x">Home</a>
      </Sheet>,
    );

    await user.click(screen.getByRole("button", { name: "Close menu" }));
    await user.keyboard("{Escape}");

    expect(onOpenChange).toHaveBeenCalledTimes(2);
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });

  it("has no axe violations", async () => {
    const { baseElement } = render(
      <Sheet open onOpenChange={() => {}} title="Menu" closeLabel="Close menu">
        <a href="/x">Home</a>
      </Sheet>,
    );

    expect((await axe(baseElement)).violations).toEqual([]);
  });
});
