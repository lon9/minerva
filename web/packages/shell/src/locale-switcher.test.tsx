import { currentLocale, initializeI18n, setLocale } from "@minerva/i18n";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it } from "vitest";
import { LocaleSwitcher } from "./locale-switcher";

initializeI18n();

describe("LocaleSwitcher", () => {
  beforeEach(async () => {
    window.localStorage.clear();
    await setLocale("en");
  });

  it("shows the current language under an accessible name", () => {
    render(<LocaleSwitcher />);

    expect(screen.getByRole("combobox", { name: "Language" }).textContent).toContain("English");
  });

  it("switches the UI language and remembers the choice", async () => {
    const user = userEvent.setup();
    render(<LocaleSwitcher />);

    // Radix Select needs pointer-capture APIs jsdom lacks, so open it with the keyboard.
    screen.getByRole("combobox", { name: "Language" }).focus();
    await user.keyboard("{Enter}");
    await user.click(await screen.findByRole("option", { name: "日本語" }));

    await waitFor(() => expect(currentLocale()).toBe("ja"));
    expect(window.localStorage.getItem("minerva.locale")).toBe("ja");
    expect(await screen.findByRole("combobox", { name: "言語" })).toBeTruthy();
  });
});
