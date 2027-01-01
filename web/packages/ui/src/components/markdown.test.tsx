import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { Markdown } from "./markdown";

describe("Markdown", () => {
  it("renders a heading as an <h1>", () => {
    render(<Markdown body="# Hello" />);
    expect(screen.getByRole("heading", { level: 1, name: "Hello" })).toBeTruthy();
  });

  it("renders a fenced code block", () => {
    render(<Markdown body={"```\nconst x = 1;\n```"} />);
    expect(screen.getByText("const x = 1;")).toBeTruthy();
  });

  it("renders a table", () => {
    render(<Markdown body={"| a | b |\n| --- | --- |\n| 1 | 2 |"} />);
    expect(screen.getByRole("table")).toBeTruthy();
  });

  it("applies prose typography classes so headings, lists, and code blocks are visually styled", () => {
    const { container } = render(<Markdown body="# Hello" />);
    expect(container.firstElementChild?.className).toContain("prose");
  });

  const hostile = [
    "<script>window.__pwned = 1</script>",
    '<img src="x" onerror="window.__pwned = 1">',
    "[click](javascript:alert(1))",
    "**bold**",
  ].join("\n\n");

  it("strips scripts, event handlers and javascript: links by default", () => {
    const { container } = render(<Markdown body={hostile} />);
    expect(container.querySelector("script")).toBeNull();
    expect(container.querySelector("[onerror]")).toBeNull();
    expect(container.querySelector('a[href^="javascript:"]')).toBeNull();
    expect(container.querySelector("strong")?.textContent).toBe("bold");
  });

  it("keeps the HTML of a body the caller declares trusted", () => {
    const { container } = render(<Markdown body={'<img src="x" onerror="1">'} trusted />);
    expect(container.querySelector("[onerror]")).not.toBeNull();
  });

  it("merges a caller-provided className with the default prose classes", () => {
    const { container } = render(<Markdown body="# Hello" className="max-w-none" />);
    const classes = container.firstElementChild?.className ?? "";
    expect(classes).toContain("prose");
    expect(classes).toContain("max-w-none");
  });
});
