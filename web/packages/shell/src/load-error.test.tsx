import { Code, ConnectError } from "@connectrpc/connect";
import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { LoadError } from "./load-error";

describe("LoadError", () => {
  it("offers Retry for a transient failure", () => {
    render(
      <LoadError title="Could not load things" error={new ConnectError("down", Code.Unavailable)} onRetry={vi.fn()} />,
    );

    expect(screen.getByText("Could not load things")).toBeTruthy();
    expect(screen.getByRole("button", { name: /retry/i })).toBeTruthy();
  });

  it("explains missing permission and does not offer Retry for permission_denied", () => {
    render(
      <LoadError
        title="Could not load things"
        error={new ConnectError("nope", Code.PermissionDenied)}
        onRetry={vi.fn()}
      />,
    );

    expect(screen.queryByText("Could not load things")).toBeNull();
    expect(screen.getByRole("alert").textContent).toMatch(/permission/i);
    expect(screen.getByRole("alert").textContent).toMatch(/permissionDeniedBody/);
    expect(screen.queryByRole("button", { name: /retry/i })).toBeNull();
  });

  it("keeps the title and Retry when no error is given", () => {
    render(<LoadError title="Could not load things" onRetry={vi.fn()} />);

    expect(screen.getByRole("button", { name: /retry/i })).toBeTruthy();
  });

  it("shows the trace id of an internal error so it can be quoted to an operator", () => {
    const traceId = "0102030405060708090a0b0c0d0e0f10";
    render(
      <LoadError
        title="Could not load things"
        error={new ConnectError(`internal error (trace_id=${traceId})`, Code.Internal)}
        onRetry={vi.fn()}
      />,
    );

    expect(screen.getByRole("alert").textContent).toContain(traceId);
  });

  it("shows no trace line when the error carries none", () => {
    render(
      <LoadError title="Could not load things" error={new ConnectError("down", Code.Unavailable)} onRetry={vi.fn()} />,
    );

    expect(screen.getByRole("alert").textContent).not.toMatch(/traceId/);
  });
});
