import {
  Background,
  Controls,
  type Edge,
  Handle,
  MarkerType,
  type Node,
  type NodeProps,
  Position,
  ReactFlow,
} from "@xyflow/react";
import React, { useMemo } from "react";
import "@xyflow/react/dist/style.css";
import "./dag-canvas.css";
import { DAG_NODE_HEIGHT, DAG_NODE_WIDTH, layoutDag } from "./layout";

export interface DagCanvasNode {
  id: string;
  title: string;
  subtitle?: string;
  /** Tailwind classes for the node's colour (background/text/border). */
  className: string;
}

export interface DagCanvasEdge {
  id: string;
  source: string;
  target: string;
  dashed: boolean;
}

interface DagNodeData extends Record<string, unknown> {
  title: string;
  subtitle?: string;
  className: string;
  selected: boolean;
  onSelect?: (id: string) => void;
}

function DagNode({ id, data }: NodeProps<Node<DagNodeData>>): React.ReactElement {
  return (
    // biome-ignore lint/a11y/useSemanticElements: React Flow node wrapper; a native button cannot contain the node layout
    <div
      role="button"
      tabIndex={0}
      data-testid={`dag-node-${id}`}
      aria-pressed={data.selected}
      onClick={() => data.onSelect?.(id)}
      onKeyDown={(event) => {
        if (event.key !== "Enter" && event.key !== " ") return;
        event.preventDefault(); // Space would otherwise scroll the page
        data.onSelect?.(id);
      }}
      style={{ width: DAG_NODE_WIDTH, height: DAG_NODE_HEIGHT }}
      className={`nopan flex flex-col justify-center rounded border-2 px-3 text-sm cursor-pointer ${data.className} ${
        data.selected ? "ring-2 ring-primary" : ""
      }`}
    >
      <Handle type="target" position={Position.Left} isConnectable={false} />
      <span className="font-medium truncate">{data.title}</span>
      {data.subtitle && <span className="text-xs truncate">{data.subtitle}</span>}
      <Handle type="source" position={Position.Right} isConnectable={false} />
    </div>
  );
}

const NODE_TYPES = { dag: DagNode };
const SOFT_EDGE_DASH = "6 4";

interface DagCanvasProps {
  nodes: DagCanvasNode[];
  edges: DagCanvasEdge[];
  selectedId?: string | null;
  onSelect?: (id: string) => void;
  emptyMessage?: string;
  /** Tailwind height classes for the canvas; defaults to a compact 24rem. */
  heightClassName?: string;
}

/**
 * Read-only DAG view: dagre lays it out left to right and xyflow draws it.
 * Nodes can be selected (click / Enter / Space) but never dragged or connected -
 * the Operator screens only inspect the graph.
 */
export function DagCanvas({
  nodes,
  edges,
  selectedId = null,
  onSelect,
  emptyMessage,
  heightClassName = "h-96",
}: DagCanvasProps): React.ReactElement {
  const flowNodes = useMemo<Node<DagNodeData>[]>(() => {
    const positions = layoutDag(nodes, edges);
    return nodes.map((node) => ({
      id: node.id,
      type: "dag",
      position: positions.get(node.id) ?? { x: 0, y: 0 },
      draggable: false,
      connectable: false,
      data: {
        title: node.title,
        subtitle: node.subtitle,
        className: node.className,
        selected: node.id === selectedId,
        onSelect,
      },
    }));
  }, [nodes, edges, selectedId, onSelect]);

  const flowEdges = useMemo<Edge[]>(
    () =>
      edges.map((edge) => ({
        id: edge.id,
        source: edge.source,
        target: edge.target,
        markerEnd: { type: MarkerType.ArrowClosed },
        style: edge.dashed ? { strokeDasharray: SOFT_EDGE_DASH } : undefined,
      })),
    [edges],
  );

  if (nodes.length === 0) {
    return <p className="text-muted-foreground p-4">{emptyMessage ?? "Nothing to show"}</p>;
  }

  return (
    <div className={`dag-canvas ${heightClassName} w-full border border-input rounded`}>
      <ReactFlow
        // Re-fit when the node set changes (Project selection, polling
        // bringing in the first tasks); fitView alone only runs on mount.
        key={nodes.map((node) => node.id).join("|")}
        nodes={flowNodes}
        edges={flowEdges}
        nodeTypes={NODE_TYPES}
        nodesDraggable={false}
        nodesConnectable={false}
        // DagNode is the single tab stop; xyflow's own wrapper would be a second.
        nodesFocusable={false}
        fitView
        proOptions={{ hideAttribution: true }}
      >
        <Background />
        <Controls showInteractive={false} />
      </ReactFlow>
    </div>
  );
}
