import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test, vi } from "vitest";
import { Switch } from "./switch";

describe("Switch", () => {
  test("exposes its state as a switch and reports the next value on click", async () => {
    // Arrange
    const onCheckedChange = vi.fn();
    render(<Switch aria-label="Auto-activate" checked={false} onCheckedChange={onCheckedChange} />);

    // Act
    const control = screen.getByRole("switch", { name: "Auto-activate" });
    await userEvent.click(control);

    // Assert
    expect(control.getAttribute("aria-checked")).toBe("false");
    expect(onCheckedChange).toHaveBeenCalledWith(true);
  });

  test("reflects the checked prop and is inert while disabled", async () => {
    // Arrange
    const onCheckedChange = vi.fn();
    render(<Switch aria-label="Auto-activate" checked disabled onCheckedChange={onCheckedChange} />);

    // Act
    const control = screen.getByRole("switch", { name: "Auto-activate" });
    await userEvent.click(control);

    // Assert
    expect(control.getAttribute("aria-checked")).toBe("true");
    expect(onCheckedChange).not.toHaveBeenCalled();
  });
});
