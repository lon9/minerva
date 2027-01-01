import { describe, expect, it } from "vitest";
import { computeAutoArrangePositions, computeLayeredPositions, NODE_HEIGHT, NODE_WIDTH } from "./graph-layout";

describe("computeLayeredPositions", () => {
  it("places a node with no outgoing membership edge at layer 0", () => {
    const positions = computeLayeredPositions([{ id: "group:group-1" }], []);

    expect(positions.get("group:group-1")).toEqual({ x: 0, y: 0 });
  });

  it("places a member one layer to the right of the group it belongs to", () => {
    const positions = computeLayeredPositions(
      [{ id: "user:user-1" }, { id: "group:group-1" }],
      [{ source: "group:group-1", target: "user:user-1" }],
    );

    expect(positions.get("group:group-1")?.x).toBe(0);
    expect(positions.get("user:user-1")?.x).toBeGreaterThan(positions.get("group:group-1")?.x ?? 0);
  });

  it("places a nested group one layer to the right of its parent group", () => {
    const positions = computeLayeredPositions(
      [{ id: "group:child" }, { id: "group:parent" }],
      [{ source: "group:parent", target: "group:child" }],
    );

    expect(positions.get("group:parent")?.x).toBe(0);
    expect(positions.get("group:child")?.x).toBeGreaterThan(0);
  });

  it("places a grandchild two layers to the right of the root group", () => {
    const positions = computeLayeredPositions(
      [{ id: "group:root" }, { id: "group:mid" }, { id: "user:leaf" }],
      [
        { source: "group:root", target: "group:mid" },
        { source: "group:mid", target: "user:leaf" },
      ],
    );

    const rootX = positions.get("group:root")?.x ?? 0;
    const midX = positions.get("group:mid")?.x ?? 0;
    const leafX = positions.get("user:leaf")?.x ?? 0;

    expect(midX).toBeGreaterThan(rootX);
    expect(leafX).toBeGreaterThan(midX);
  });

  it("stacks siblings in the same layer at different y coordinates", () => {
    const positions = computeLayeredPositions(
      [{ id: "user:a" }, { id: "user:b" }, { id: "group:g" }],
      [
        { source: "group:g", target: "user:a" },
        { source: "group:g", target: "user:b" },
      ],
    );

    const yA = positions.get("user:a")?.y ?? 0;
    const yB = positions.get("user:b")?.y ?? 0;

    expect(yA).not.toBe(yB);
  });

  it("uses a node's deepest membership when it belongs to groups at different depths", () => {
    const positions = computeLayeredPositions(
      [{ id: "group:root" }, { id: "group:mid" }, { id: "user:both" }],
      [
        { source: "group:root", target: "group:mid" },
        { source: "group:root", target: "user:both" },
        { source: "group:mid", target: "user:both" },
      ],
    );

    const midX = positions.get("group:mid")?.x ?? 0;
    const bothX = positions.get("user:both")?.x ?? 0;

    expect(bothX).toBeGreaterThan(midX);
  });

  it("does not infinite-loop when memberships form a cycle", () => {
    const positions = computeLayeredPositions(
      [{ id: "group:a" }, { id: "group:b" }],
      [
        { source: "group:b", target: "group:a" },
        { source: "group:a", target: "group:b" },
      ],
    );

    expect(positions.get("group:a")).toBeDefined();
    expect(positions.get("group:b")).toBeDefined();
  });

  it("returns an empty map for no nodes", () => {
    expect(computeLayeredPositions([], []).size).toBe(0);
  });

  it("keeps an already-positioned node at its existing coordinates", () => {
    const existingPositions = new Map([["user:a", { x: 0, y: 192 }]]);

    const positions = computeLayeredPositions([{ id: "user:a" }], [], existingPositions);

    expect(positions.get("user:a")).toEqual({ x: 0, y: 192 });
  });

  it("does not seat a newly-arriving sibling on a row an existing node already occupies", () => {
    // Regression: on page load, entity/membership queries resolve at
    // different times, so this runs incrementally against a growing node
    // list. A node placed in an earlier pass must not be overlapped by one
    // discovered in a later pass landing on the same computed row.
    const existingPositions = new Map([["user:a", { x: 0, y: 0 }]]);

    const positions = computeLayeredPositions([{ id: "user:a" }, { id: "user:b" }], [], existingPositions);

    expect(positions.get("user:a")).toEqual({ x: 0, y: 0 });
    expect(positions.get("user:b")).not.toEqual(positions.get("user:a"));
  });
});

describe("computeAutoArrangePositions", () => {
  it("returns an empty map for no nodes", () => {
    expect(computeAutoArrangePositions([], []).size).toBe(0);
  });

  it("places a member to the right of the group it belongs to", () => {
    const positions = computeAutoArrangePositions(
      [{ id: "user:user-1" }, { id: "group:group-1" }],
      [{ source: "group:group-1", target: "user:user-1" }],
    );

    expect(positions.get("user:user-1")!.x).toBeGreaterThan(positions.get("group:group-1")!.x);
  });

  it("gives disconnected root nodes distinct, non-overlapping coordinates instead of stacking them in one column", () => {
    // Regression: unrelated entities (no group membership at all) used to
    // pile into a single vertical column, which is what looked "unnatural."
    // A real layout algorithm should still spread them out, using more than
    // one axis, with a gap of at least a node's width/height between any two.
    const rootNodes = Array.from({ length: 12 }, (_, i) => ({ id: `user:u${i}` }));

    const positions = computeAutoArrangePositions(rootNodes, []);

    const distinctX = new Set([...positions.values()].map((p) => p.x));
    expect(distinctX.size).toBeGreaterThan(1);

    const points = [...positions.values()];
    for (let i = 0; i < points.length; i++) {
      for (let j = i + 1; j < points.length; j++) {
        const dx = Math.abs(points[i].x - points[j].x);
        const dy = Math.abs(points[i].y - points[j].y);
        expect(dx < NODE_WIDTH && dy < NODE_HEIGHT).toBe(false);
      }
    }
  });

  it("spreads even a handful of disconnected root nodes across more than one column, not just one long vertical column", () => {
    // Regression: a fixed "6 components before wrapping" cap meant any
    // graph with 6 or fewer unrelated entities — an easy count for a small
    // or freshly-seeded org — always rendered as a single vertical column,
    // since the cap was never reached. 4 nodes should already form a 2D
    // grid, not a straight vertical line.
    const rootNodes = Array.from({ length: 4 }, (_, i) => ({ id: `user:u${i}` }));

    const positions = computeAutoArrangePositions(rootNodes, []);

    const distinctX = new Set([...positions.values()].map((p) => p.x));
    expect(distinctX.size).toBeGreaterThan(1);
  });

  it("places two disconnected root nodes side by side instead of stacked", () => {
    const positions = computeAutoArrangePositions([{ id: "user:a" }, { id: "user:b" }], []);

    expect(positions.get("user:a")?.y).toBe(positions.get("user:b")?.y);
    expect(positions.get("user:a")?.x).not.toBe(positions.get("user:b")?.x);
  });

  it("recomputes every node's position on each call, ignoring any prior placement", () => {
    const first = computeAutoArrangePositions([{ id: "user:a" }, { id: "user:b" }], []);
    const second = computeAutoArrangePositions([{ id: "user:a" }, { id: "user:b" }], []);

    expect(second).toEqual(first);
  });

  it("does not infinite-loop when memberships form a cycle", () => {
    const positions = computeAutoArrangePositions(
      [{ id: "group:a" }, { id: "group:b" }],
      [
        { source: "group:b", target: "group:a" },
        { source: "group:a", target: "group:b" },
      ],
    );

    expect(positions.get("group:a")).toBeDefined();
    expect(positions.get("group:b")).toBeDefined();
  });
});
