import { initializeI18n } from "@minerva/i18n";
import { render, screen } from "@testing-library/react";
import { createMemoryRouter, RouterProvider } from "react-router-dom";
import { describe, expect, it } from "vitest";
import { NotFoundPage, RouteErrorPage, RouteFallback } from "./route-fallback";

initializeI18n();

function Boom(): never {
  throw new Error("kaboom");
}

describe("RouteFallback", () => {
  it("announces loading as a status region", () => {
    render(<RouteFallback />);

    expect(screen.getByRole("status", { name: "Loading..." })).toBeTruthy();
  });
});

describe("NotFoundPage", () => {
  it("offers a link back home", () => {
    const router = createMemoryRouter([{ path: "*", element: <NotFoundPage /> }], { initialEntries: ["/x"] });
    render(<RouterProvider router={router} />);

    expect(screen.getByRole("heading", { name: "Page not found" })).toBeTruthy();
    expect(screen.getByRole("link", { name: "Go to home" }).getAttribute("href")).toBe("/");
  });
});

describe("RouteErrorPage", () => {
  it("shows the thrown message instead of a blank screen", () => {
    const router = createMemoryRouter([{ path: "/", element: <Boom />, errorElement: <RouteErrorPage /> }]);
    render(<RouterProvider router={router} />);

    expect(screen.getByRole("alert").textContent).toContain("kaboom");
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  it("renders the not-found page for a 404 route response", () => {
    const router = createMemoryRouter([
      {
        path: "/",
        loader: () => {
          throw new Response("", { status: 404 });
        },
        element: <div />,
        errorElement: <RouteErrorPage />,
      },
    ]);
    render(<RouterProvider router={router} />);

    return screen.findByRole("heading", { name: "Page not found" });
  });
});
