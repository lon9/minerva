import React, { createContext, useCallback, useContext, useMemo, useState } from "react";
import type { LabelAnchor } from "./graph-label-layout";

interface EdgeLabelLayout {
  readonly anchors: ReadonlyMap<string, LabelAnchor>;
  readonly report: (id: string, anchor: LabelAnchor) => void;
  readonly forget: (id: string) => void;
}

const NO_ANCHORS: ReadonlyMap<string, LabelAnchor> = new Map();

// Outside a provider (standalone edge, unit tests) labels simply stay put.
const EdgeLabelLayoutContext = createContext<EdgeLabelLayout>({
  anchors: NO_ANCHORS,
  report: () => undefined,
  forget: () => undefined,
});

/**
 * Collects every edge label's anchor so each label can be pushed clear of the
 * others (see resolveLabelOffsets). Edges report from a layout effect; a report
 * that changes nothing returns the same state, so it cannot loop.
 */
export function EdgeLabelLayoutProvider({ children }: { children: React.ReactNode }): React.ReactElement {
  const [anchors, setAnchors] = useState<ReadonlyMap<string, LabelAnchor>>(NO_ANCHORS);

  const report = useCallback((id: string, anchor: LabelAnchor) => {
    setAnchors((current) => {
      const existing = current.get(id);
      if (existing && existing.x === anchor.x && existing.y === anchor.y) return current;
      return new Map(current).set(id, anchor);
    });
  }, []);

  const forget = useCallback((id: string) => {
    setAnchors((current) => {
      if (!current.has(id)) return current;
      const next = new Map(current);
      next.delete(id);
      return next;
    });
  }, []);

  const value = useMemo(() => ({ anchors, report, forget }), [anchors, report, forget]);
  return <EdgeLabelLayoutContext.Provider value={value}>{children}</EdgeLabelLayoutContext.Provider>;
}

export function useEdgeLabelLayout(): EdgeLabelLayout {
  return useContext(EdgeLabelLayoutContext);
}
