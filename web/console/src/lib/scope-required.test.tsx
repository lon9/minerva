import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { CurrentEnvironmentLine, NoEnvironments, ScopeRequired } from "./scope-required";

describe("ScopeRequired", () => {
  it("tells the user which sidebar selection the page needs", () => {
    render(<ScopeRequired scope="project" purpose="see its builds" />);

    expect(screen.getByText("Select a project in the sidebar to see its builds.")).toBeTruthy();
  });

  it("uses the right article for an organization", () => {
    render(<ScopeRequired scope="organization" purpose="view its members" />);

    expect(screen.getByText("Select an organization in the sidebar to view its members.")).toBeTruthy();
  });

  it("points to the Environments page when the project has none", () => {
    render(<NoEnvironments />);

    expect(screen.getByText(/no environments yet; create one on the Environments page/)).toBeTruthy();
  });
});

describe("CurrentEnvironmentLine", () => {
  it("names the environment the page operates on", () => {
    render(<CurrentEnvironmentLine name="production" />);

    expect(screen.getByText("production")).toBeTruthy();
  });

  it("renders nothing without an environment", () => {
    const { container } = render(<CurrentEnvironmentLine name={undefined} />);

    expect(container.textContent).toBe("");
  });
});
