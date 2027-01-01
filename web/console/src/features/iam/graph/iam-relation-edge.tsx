import { BaseEdge, EdgeLabelRenderer, type EdgeProps, getBezierPath, useReactFlow, useViewport } from "@xyflow/react";
import React, { useLayoutEffect, useMemo } from "react";
import { useEdgeLabelLayout } from "./edge-label-layout";
import { resolveLabelOffsets } from "./graph-label-layout";
import type { GraphEdge } from "./graph-model";

// Renders the relationship's own delete button (rather than relying solely
// on selecting the edge and pressing Delete) so removing a membership is
// discoverable directly on the canvas.
export function IamRelationEdge({
  id,
  sourceX,
  sourceY,
  targetX,
  targetY,
  sourcePosition,
  targetPosition,
  label,
  markerStart,
  markerEnd,
}: EdgeProps<GraphEdge>): React.ReactElement {
  const { deleteElements } = useReactFlow();
  // The label lives inside the zoomed viewport, so fitView would shrink its
  // 24px button below the WCAG 2.5.8 minimum target size. Counter-scale it so
  // the control keeps its on-screen size at any zoom.
  const { zoom } = useViewport();
  const [path, labelX, labelY] = getBezierPath({
    sourceX,
    sourceY,
    sourcePosition,
    targetX,
    targetY,
    targetPosition,
  });

  // Labels of edges that converge would sit on top of each other and obscure
  // each other's buttons; report this label's anchor and shift it clear.
  const { anchors, report, forget } = useEdgeLabelLayout();
  useLayoutEffect(() => {
    report(id, { x: labelX, y: labelY });
    return () => forget(id);
  }, [id, labelX, labelY, report, forget]);
  const labelOffsetY = useMemo(() => resolveLabelOffsets(anchors, zoom).get(id) ?? 0, [anchors, zoom, id]);

  return (
    <>
      <BaseEdge path={path} markerStart={markerStart} markerEnd={markerEnd} />
      <EdgeLabelRenderer>
        <div
          className="iam-relation-edge-label"
          style={{
            position: "absolute",
            transform: `translate(-50%, -50%) translate(${labelX}px, ${labelY + labelOffsetY}px) scale(${1 / zoom})`,
            pointerEvents: "all",
          }}
        >
          <span>{label}</span>
          <button
            type="button"
            aria-label={`Remove relationship: ${label}`}
            onClick={() => deleteElements({ edges: [{ id }] })}
          >
            ×
          </button>
        </div>
      </EdgeLabelRenderer>
    </>
  );
}
