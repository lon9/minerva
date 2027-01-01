import { render } from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { beforeEach, describe, expect, it } from "vitest";
import { rememberLastScope } from "../lib/routing/last-scope";
import { HomeRedirect } from "./home-redirect";

function renderHome() {
  const router = createMemoryRouter(
    [
      { path: "/", element: <HomeRedirect /> },
      { path: "*", element: <div>elsewhere</div> },
    ],
    { initialEntries: ["/"] },
  );
  render(<RouterProvider router={router} />);
  return router;
}

describe("HomeRedirect", () => {
  beforeEach(() => window.localStorage.clear());

  it("sends a first-time visitor to the organization picker", () => {
    const router = renderHome();

    expect(router.state.location.pathname).toBe("/o");
  });

  it("returns to the last project", () => {
    rememberLastScope({ org: "acme-o1", project: "web-p1" });

    const router = renderHome();

    expect(router.state.location.pathname).toBe("/o/acme-o1/p/web-p1");
  });

  it("returns to the last organization when no project was open", () => {
    rememberLastScope({ org: "acme-o1" });

    const router = renderHome();

    expect(router.state.location.pathname).toBe("/o/acme-o1");
  });

  it("replaces / in history so Back does not bounce through it", () => {
    const router = renderHome();

    expect(router.state.historyAction).toBe("REPLACE");
  });
});
