import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { THEME_STORAGE_KEY, ThemeProvider } from "./theme";
import { ThemeSwitcher } from "./theme-switcher";

const LABELS = { label: "Theme", light: "Light", dark: "Dark", system: "System" };

describe("ThemeSwitcher", () => {
  it("shows the current preference and changes it", async () => {
    localStorage.clear();
    const user = userEvent.setup();
    render(
      <ThemeProvider>
        <ThemeSwitcher labels={LABELS} />
      </ThemeProvider>,
    );
    const trigger = screen.getByRole("combobox", { name: "Theme" });
    expect(trigger.textContent).toContain("System");
    await user.click(trigger);
    await user.click(await screen.findByRole("option", { name: "Dark" }));
    expect(localStorage.getItem(THEME_STORAGE_KEY)).toBe("dark");
    expect(document.documentElement.classList.contains("dark")).toBe(true);
  });
});
