import { act, render, screen } from "@testing-library/react";
import { MemoryRouter, useNavigate } from "react-router-dom";
import { afterEach, describe, expect, it } from "vitest";
import { RouteAnnouncer } from "./route-announcer";

afterEach(() => {
  document.title = "";
});

let go: (to: string) => void = () => undefined;
function Harness(): null {
  go = useNavigate();
  return null;
}

describe("RouteAnnouncer", () => {
  it("announces nothing on first render, then the new title after a navigation", async () => {
    document.title = "Dashboard · minerva";
    render(
      <MemoryRouter>
        <Harness />
        <RouteAnnouncer />
      </MemoryRouter>,
    );
    expect(screen.getByTestId("route-announcer").textContent).toBe("");

    act(() => go("/builds"));
    await act(async () => {
      document.title = "Builds · minerva";
    });
    expect(screen.getByTestId("route-announcer").textContent).toBe("Builds · minerva");
  });
});
