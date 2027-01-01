import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, test } from "vitest";
import { Select } from "./select";

const LONG_LABEL = "a-very-long-option-label-".repeat(8);
const options = [{ value: "long", label: LONG_LABEL }];

describe("Select", () => {
  test("truncates a long selected label so the trigger cannot widen its container", () => {
    // Arrange / Act
    render(<Select options={options} value="long" aria-label="target" />);

    // Assert
    const trigger = screen.getByRole("combobox", { name: "target" });
    expect(trigger.className).toContain("min-w-0");
    expect(trigger.className).toContain("text-left");
    expect(trigger.querySelector("span")?.className).toContain("truncate");
  });

  test("keeps long option labels within the popup width", async () => {
    // Arrange
    render(<Select options={options} aria-label="target" />);

    // Act
    await userEvent.click(screen.getByRole("combobox", { name: "target" }));

    // Assert
    const option = await screen.findByRole("option");
    expect(option.className).toContain("min-w-0");
    expect(option.querySelector(".break-words")?.className).toContain("min-w-0");
  });
});
