import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ManagedBy, managerOf } from "./managed-by";

describe("managerOf", () => {
  it("returns the manager written by apply", () => {
    // Arrange
    const labels = { "paas.dev/managed-by": "project-shop" };

    // Act / Assert
    expect(managerOf(labels)).toBe("project-shop");
  });

  it("returns undefined when the resource carries no mark", () => {
    expect(managerOf({})).toBeUndefined();
    expect(managerOf(undefined)).toBeUndefined();
  });

  it("treats an empty value as no mark", () => {
    expect(managerOf({ "paas.dev/managed-by": "" })).toBeUndefined();
  });
});

describe("ManagedBy", () => {
  it("shows the manager name", () => {
    render(<ManagedBy labels={{ "paas.dev/managed-by": "project-shop" }} />);

    expect(screen.getByText("project-shop")).toBeTruthy();
  });

  it("renders a dash placeholder when unmanaged, so the cell is never blank", () => {
    render(<ManagedBy labels={{}} />);

    expect(screen.getByText("—")).toBeTruthy();
  });
});
