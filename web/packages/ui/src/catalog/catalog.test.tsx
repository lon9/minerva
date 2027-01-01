import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { axe } from "vitest-axe";
import { ThemeProvider } from "../theme/theme";
import { UiCatalog } from "./catalog";

// jsdom does not compute layout or colors, so color-contrast is verified in a
// real browser in Phase 5; this guards structure, names and ARIA usage.
function renderCatalog(dark: boolean) {
  localStorage.setItem("minerva.theme", dark ? "dark" : "light");
  return render(
    <ThemeProvider>
      <UiCatalog />
    </ThemeProvider>,
  );
}

describe("UiCatalog", () => {
  it.each([false, true])("has no axe violations (dark=%s)", async (dark) => {
    const { container } = renderCatalog(dark);
    expect(await axe(container, { rules: { "color-contrast": { enabled: false } } })).toHaveNoViolations();
  });

  it("showcases every public component section", () => {
    renderCatalog(false);
    for (const name of [
      "Buttons",
      "Badges and status",
      "Form",
      "Switch",
      "Select",
      "Tabs",
      "Card",
      "Data table",
      "Table cells",
      "Form dialog",
      "Empty state",
      "Skeleton",
      "Code block",
      "Dialogs",
      "Toast",
      "Command palette",
    ]) {
      expect(screen.getByRole("heading", { name })).toBeTruthy();
    }
  });
});
