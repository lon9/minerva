import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { DagCanvas } from "./dag-canvas";

// @xyflow/react measures node/pane dimensions via ResizeObserver, which jsdom
// doesn't implement.
class ResizeObserverStub {
  observe(): void {}
  unobserve(): void {}
  disconnect(): void {}
}
(globalThis as any).ResizeObserver = ResizeObserverStub;

const nodes = [
  { id: "application", title: "application", subtitle: "Stage 1", className: "bg-red-100" },
  { id: "iam", title: "iam", subtitle: "Stage 2", className: "bg-gray-100" },
];
const edges = [{ id: "application->iam", source: "application", target: "iam", dashed: true }];

describe("DagCanvas", () => {
  it("renders every node's title and subtitle", () => {
    render(<DagCanvas nodes={nodes} edges={edges} />);

    expect(screen.getByText("application")).toBeTruthy();
    expect(screen.getByText("Stage 2")).toBeTruthy();
  });

  it("reports the clicked node through onSelect", async () => {
    const onSelect = vi.fn();
    render(<DagCanvas nodes={nodes} edges={edges} onSelect={onSelect} />);

    await userEvent.click(screen.getByText("iam"));

    expect(onSelect).toHaveBeenCalledWith("iam");
  });

  it("selects on Space without letting the page scroll", async () => {
    const onSelect = vi.fn();
    render(<DagCanvas nodes={nodes} edges={edges} onSelect={onSelect} />);
    const node = screen.getByTestId("dag-node-iam");

    const notPrevented = fireEvent.keyDown(node, { key: " " });

    expect(onSelect).toHaveBeenCalledWith("iam");
    expect(notPrevented).toBe(false);
  });

  it("marks the selected node", () => {
    render(<DagCanvas nodes={nodes} edges={edges} selectedId="iam" />);

    expect(screen.getByTestId("dag-node-iam").getAttribute("aria-pressed")).toBe("true");
    expect(screen.getByTestId("dag-node-application").getAttribute("aria-pressed")).toBe("false");
  });

  it("shows an empty message when there are no nodes", () => {
    render(<DagCanvas nodes={[]} edges={[]} emptyMessage="Nothing here" />);

    expect(screen.getByText("Nothing here")).toBeTruthy();
  });
});
