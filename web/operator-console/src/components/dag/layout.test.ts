import { describe, expect, it } from "vitest";
import { DAG_NODE_HEIGHT, DAG_NODE_WIDTH, layoutDag } from "./layout";

describe("layoutDag", () => {
  it("returns no positions for no nodes", () => {
    expect(layoutDag([], []).size).toBe(0);
  });

  it("places every node and lays edges out left to right (source left of target)", () => {
    const positions = layoutDag(
      [{ id: "a" }, { id: "b" }, { id: "c" }],
      [
        { source: "a", target: "b" },
        { source: "b", target: "c" },
      ],
    );

    expect(positions.size).toBe(3);
    expect(positions.get("a")!.x).toBeLessThan(positions.get("b")!.x);
    expect(positions.get("b")!.x).toBeLessThan(positions.get("c")!.x);
  });

  it("does not overlap siblings that share a rank", () => {
    const positions = layoutDag(
      [{ id: "root" }, { id: "x" }, { id: "y" }],
      [
        { source: "root", target: "x" },
        { source: "root", target: "y" },
      ],
    );

    const x = positions.get("x")!;
    const y = positions.get("y")!;
    expect(x.x).toBe(y.x);
    expect(Math.abs(x.y - y.y)).toBeGreaterThanOrEqual(DAG_NODE_HEIGHT);
  });

  it("gives disconnected nodes their own position instead of stacking them", () => {
    const positions = layoutDag([{ id: "p" }, { id: "q" }], []);

    const p = positions.get("p")!;
    const q = positions.get("q")!;
    const apart = Math.abs(p.x - q.x) >= DAG_NODE_WIDTH || Math.abs(p.y - q.y) >= DAG_NODE_HEIGHT;
    expect(apart).toBe(true);
  });

  it("ignores edges that reference unknown nodes", () => {
    const positions = layoutDag([{ id: "a" }], [{ source: "a", target: "ghost" }]);

    expect([...positions.keys()]).toEqual(["a"]);
  });

  it("does not loop forever on a cycle", () => {
    const positions = layoutDag(
      [{ id: "a" }, { id: "b" }],
      [
        { source: "a", target: "b" },
        { source: "b", target: "a" },
      ],
    );

    expect(positions.size).toBe(2);
  });
});
