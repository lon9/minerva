import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ScopedRouter } from "../../test/scoped-router";
import { NoEnvironmentPage } from "./environment-gate";

describe("NoEnvironmentPage", () => {
  it("explains an Environment is needed and links to the Environments page", () => {
    render(
      <ScopedRouter scope="project">
        <NoEnvironmentPage pageId="applications" />
      </ScopedRouter>,
    );

    expect(screen.getByRole("heading", { name: "Applications" })).toBeTruthy();
    expect(screen.getByText(/Applications needs an Environment/)).toBeTruthy();
    expect(screen.getByRole("link", { name: /Environments/ }).getAttribute("href")).toBe(
      "/o/acme-o1/p/web-p1/environments",
    );
  });
});
