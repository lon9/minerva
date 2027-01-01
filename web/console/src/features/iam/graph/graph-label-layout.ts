// Edges that converge on the same area put their delete-button labels almost
// on top of each other, and an obscured button fails the WCAG 2.5.8 target
// size. resolveLabelOffsets spreads those labels vertically.

/** Vertical room one label needs on screen: the 24px button plus a margin. */
export const LABEL_MIN_GAP_PX = 28;

/** Labels further apart than this (on screen) horizontally cannot overlap. */
export const LABEL_WIDTH_PX = 120;

export interface LabelAnchor {
  readonly x: number;
  readonly y: number;
}

/**
 * Returns, per label id, the vertical offset (flow units, never negative) that
 * keeps every label at least LABEL_MIN_GAP_PX (screen px) below any label it
 * could overlap horizontally. Labels are placed top to bottom, so an earlier
 * label never moves; ties are broken by id to keep the result deterministic.
 */
export function resolveLabelOffsets(anchors: ReadonlyMap<string, LabelAnchor>, zoom: number): Map<string, number> {
  const gap = LABEL_MIN_GAP_PX / zoom;
  const reach = LABEL_WIDTH_PX / zoom;
  const ordered = [...anchors.entries()].sort(([idA, a], [idB, b]) => a.y - b.y || a.x - b.x || idA.localeCompare(idB));

  const placed: Array<{ x: number; y: number }> = [];
  const offsets = new Map<string, number>();
  for (const [id, anchor] of ordered) {
    const blockingY = placed.filter((other) => Math.abs(other.x - anchor.x) < reach).map((other) => other.y + gap);
    const y = Math.max(anchor.y, ...blockingY);
    placed.push({ x: anchor.x, y });
    offsets.set(id, y - anchor.y);
  }
  return offsets;
}
