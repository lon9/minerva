import type { ApiClients } from "@minerva/api-client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { FunctionInvoke, parseHeaderLines } from "./function-invoke";

const encode = (s: string): Uint8Array => new TextEncoder().encode(s);

function clientsWith(invokeFunction: ReturnType<typeof vi.fn>): ApiClients {
  return { functionAdmin: { invokeFunction } } as unknown as ApiClients;
}

function renderInvoke(invokeFunction: ReturnType<typeof vi.fn>) {
  const queryClient = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
  return render(
    <QueryClientProvider client={queryClient}>
      <FunctionInvoke
        apiClients={clientsWith(invokeFunction)}
        projectId="p-1"
        environmentId="env-1"
        functionId="fn-1"
        name="hello"
      />
    </QueryClientProvider>,
  );
}

describe("parseHeaderLines", () => {
  it("reads one Name: value pair per line and skips blank lines", () => {
    expect(parseHeaderLines("Content-Type: application/json\n\nX-Test:  a: b ")).toEqual({
      "Content-Type": "application/json",
      "X-Test": "a: b",
    });
  });

  it("rejects a line without a colon", () => {
    expect(() => parseHeaderLines("oops")).toThrow(/oops/);
  });
});

describe("FunctionInvoke", () => {
  it("sends the request and shows the status, headers, body and duration", async () => {
    const invoke = vi.fn().mockResolvedValue({
      statusCode: 201,
      headers: { "Content-Type": "text/plain" },
      body: encode("created"),
      truncated: false,
      durationMs: 42n,
    });
    renderInvoke(invoke);

    const user = userEvent.setup();
    await user.click(screen.getByRole("combobox", { name: "Method" }));
    await user.click(await screen.findByRole("option", { name: "POST" }));
    fireEvent.change(screen.getByLabelText("Path"), { target: { value: "/items?x=1" } });
    fireEvent.change(screen.getByLabelText("Headers"), { target: { value: "Content-Type: application/json" } });
    fireEvent.change(screen.getByLabelText("Body"), { target: { value: '{"a":1}' } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));

    expect(await screen.findByText("201")).toBeTruthy();
    expect(screen.getByText("created")).toBeTruthy();
    expect(screen.getByText(/Content-Type: text\/plain/)).toBeTruthy();
    expect(screen.getByText(/42 ms/)).toBeTruthy();
    expect(invoke).toHaveBeenCalledWith({
      projectId: "p-1",
      environmentId: "env-1",
      functionId: "fn-1",
      method: "POST",
      path: "/items?x=1",
      headers: { "Content-Type": "application/json" },
      body: encode('{"a":1}'),
    });
  });

  it("shows a non-2xx answer as a result, not as an error", async () => {
    renderInvoke(
      vi
        .fn()
        .mockResolvedValue({ statusCode: 500, headers: {}, body: encode("boom"), truncated: false, durationMs: 1n }),
    );

    fireEvent.click(screen.getByRole("button", { name: "Send" }));

    expect(await screen.findByText("500")).toBeTruthy();
    expect(screen.queryByText(/^Error:/)).toBeNull();
  });

  it("renders the response body as text and never as HTML", async () => {
    const html = '<img src=x onerror="alert(1)"><b>bold</b>';
    const { container } = renderInvoke(
      vi.fn().mockResolvedValue({ statusCode: 200, headers: {}, body: encode(html), truncated: false, durationMs: 1n }),
    );

    fireEvent.click(screen.getByRole("button", { name: "Send" }));

    expect(await screen.findByText(html)).toBeTruthy();
    expect(container.querySelector("img")).toBeNull();
    expect(container.querySelector("b")).toBeNull();
  });

  it("says when the response body was cut", async () => {
    renderInvoke(
      vi.fn().mockResolvedValue({ statusCode: 200, headers: {}, body: encode("x"), truncated: true, durationMs: 1n }),
    );

    fireEvent.click(screen.getByRole("button", { name: "Send" }));

    expect(await screen.findByText(/truncated/i)).toBeTruthy();
  });

  it("shows the RPC error when the call could not be made", async () => {
    renderInvoke(vi.fn().mockRejectedValue(new Error("[unavailable] could not reach")));

    fireEvent.click(screen.getByRole("button", { name: "Send" }));

    expect(await screen.findByText(/could not reach/)).toBeTruthy();
  });

  it("does not call the API when a header line is malformed", async () => {
    const invoke = vi.fn();
    renderInvoke(invoke);

    fireEvent.change(screen.getByLabelText("Headers"), { target: { value: "oops" } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));

    await waitFor(() => expect(screen.getByText(/oops/)).toBeTruthy());
    expect(invoke).not.toHaveBeenCalled();
  });
});
