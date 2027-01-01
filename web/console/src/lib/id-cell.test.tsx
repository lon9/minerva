import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { IdCell } from "./id-cell";

describe("IdCell", () => {
  it("shows the id in monospace", () => {
    render(<IdCell id="0b9c3a52-1d44-4f6e-9a77-6f3f2d1c8e10" />);

    expect(screen.getByText("0b9c3a52-1d44-4f6e-9a77-6f3f2d1c8e10").className).toContain("font-mono");
  });

  it("never wraps, so a narrow table scrolls instead of stacking the uuid over several lines", () => {
    render(<IdCell id="0b9c3a52-1d44-4f6e-9a77-6f3f2d1c8e10" />);

    expect(screen.getByText("0b9c3a52-1d44-4f6e-9a77-6f3f2d1c8e10").className).toContain("whitespace-nowrap");
  });
});
