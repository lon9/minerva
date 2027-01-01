import { describe, expect, it } from "vitest";
import { LABEL_MIN_GAP_PX, resolveLabelOffsets } from "./graph-label-layout";

function anchors(entries: Array<[string, number, number]>): Map<string, { x: number; y: number }> {
  return new Map(entries.map(([id, x, y]) => [id, { x, y }]));
}

describe("resolveLabelOffsets", () => {
  it("returns no offset when labels are far enough apart", () => {
    // Arrange
    const input = anchors([
      ["a", 100, 0],
      ["b", 100, 100],
    ]);

    // Act
    const offsets = resolveLabelOffsets(input, 1);

    // Assert
    expect(offsets.get("a")).toBe(0);
    expect(offsets.get("b")).toBe(0);
  });

  it("pushes the lower of two overlapping labels down to the minimum gap", () => {
    // Arrange
    const input = anchors([
      ["a", 100, 100],
      ["b", 100, 103],
    ]);

    // Act
    const offsets = resolveLabelOffsets(input, 1);

    // Assert
    expect(offsets.get("a")).toBe(0);
    expect(103 + (offsets.get("b") ?? 0) - 100).toBeGreaterThanOrEqual(LABEL_MIN_GAP_PX);
  });

  it("does not move labels that are far apart horizontally", () => {
    // Arrange
    const input = anchors([
      ["a", 0, 100],
      ["b", 1000, 101],
    ]);

    // Act
    const offsets = resolveLabelOffsets(input, 1);

    // Assert
    expect(offsets.get("b")).toBe(0);
  });

  it("scales the gap into flow units by the zoom", () => {
    // Arrange
    const input = anchors([
      ["a", 100, 100],
      ["b", 100, 100],
    ]);

    // Act
    const offsets = resolveLabelOffsets(input, 0.5);

    // Assert: 28 screen px at zoom 0.5 is 56 flow units
    expect(offsets.get("b")).toBe(LABEL_MIN_GAP_PX / 0.5);
  });

  it("cascades a stack of three labels so every neighbour keeps the gap", () => {
    // Arrange
    const input = anchors([
      ["a", 100, 100],
      ["b", 100, 102],
      ["c", 100, 104],
    ]);

    // Act
    const offsets = resolveLabelOffsets(input, 1);
    const ys = ["a", "b", "c"].map((id) => (input.get(id)?.y ?? 0) + (offsets.get(id) ?? 0));

    // Assert
    expect(ys[1] - ys[0]).toBeGreaterThanOrEqual(LABEL_MIN_GAP_PX);
    expect(ys[2] - ys[1]).toBeGreaterThanOrEqual(LABEL_MIN_GAP_PX);
  });

  it("breaks equal positions deterministically by id", () => {
    // Arrange
    const input = anchors([
      ["b", 100, 100],
      ["a", 100, 100],
    ]);

    // Act
    const offsets = resolveLabelOffsets(input, 1);

    // Assert
    expect(offsets.get("a")).toBe(0);
    expect(offsets.get("b")).toBe(LABEL_MIN_GAP_PX);
  });

  it("does not mutate its input", () => {
    // Arrange
    const input = anchors([
      ["a", 100, 100],
      ["b", 100, 101],
    ]);

    // Act
    resolveLabelOffsets(input, 1);

    // Assert
    expect(input.get("b")).toEqual({ x: 100, y: 101 });
  });
});
