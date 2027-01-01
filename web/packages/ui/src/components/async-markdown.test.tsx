import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { AsyncMarkdown } from "./async-markdown";

describe("AsyncMarkdown", () => {
  it("shows a busy region until the body has loaded, then renders it", async () => {
    // Arrange
    const load = () => Promise.resolve("# Loaded heading");

    // Act
    const { container } = render(<AsyncMarkdown load={load} errorMessage="failed" />);

    // Assert
    expect(container.querySelector("[aria-busy='true']")).not.toBeNull();
    expect(await screen.findByRole("heading", { name: "Loaded heading" })).toBeTruthy();
    expect(container.querySelector("[aria-busy='true']")).toBeNull();
  });

  it("shows the error message when loading fails", async () => {
    const load = () => Promise.reject(new Error("chunk failed"));

    render(<AsyncMarkdown load={load} errorMessage="Could not load this page" />);

    expect((await screen.findByRole("alert")).textContent).toBe("Could not load this page");
  });

  it("loads again when the loader changes and never shows the previous body for the new one", async () => {
    const { rerender } = render(<AsyncMarkdown load={() => Promise.resolve("# First")} errorMessage="failed" />);
    await screen.findByRole("heading", { name: "First" });

    rerender(<AsyncMarkdown load={() => Promise.resolve("# Second")} errorMessage="failed" />);

    expect(await screen.findByRole("heading", { name: "Second" })).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "First" })).toBeNull();
  });
});
