import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, test } from "vitest";
import { ForbiddenPage } from "./error-pages";

describe("ForbiddenPage", () => {
  // A detail screen swaps its content for this page; without the role a screen reader hears nothing (DES-UX-02).
  test("announces the denial", () => {
    render(
      <MemoryRouter>
        <ForbiddenPage />
      </MemoryRouter>,
    );

    expect(screen.getByRole("alert").textContent).toContain("Access denied");
  });
});
