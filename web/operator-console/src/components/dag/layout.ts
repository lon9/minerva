import { layout as dagreLayout, graphlib } from "@dagrejs/dagre";

export interface DagLayoutNode {
  id: string;
}

export interface DagLayoutEdge {
  source: string;
  target: string;
}

export interface DagPosition {
  x: number;
  y: number;
}

// The footprint dagre reserves per node; DagNode renders inside a box of this size.
export const DAG_NODE_WIDTH = 200;
export const DAG_NODE_HEIGHT = 72;

const RANK_SEPARATION = 96;
const NODE_SEPARATION = 32;

/**
 * Lays a DAG out left to right (each edge's source left of its target) with
 * dagre and returns each node's top-left corner - the coordinate xyflow
 * positions nodes by, whereas dagre reports centres. Edges naming an unknown
 * node are ignored; dagre's default acyclic pass tolerates a cycle.
 */
export function layoutDag(nodes: DagLayoutNode[], edges: DagLayoutEdge[]): Map<string, DagPosition> {
  const graph = new graphlib.Graph();
  graph.setGraph({ rankdir: "LR", ranksep: RANK_SEPARATION, nodesep: NODE_SEPARATION });
  graph.setDefaultEdgeLabel(() => ({}));

  const nodeIds = new Set(nodes.map((node) => node.id));
  for (const node of nodes) {
    graph.setNode(node.id, { width: DAG_NODE_WIDTH, height: DAG_NODE_HEIGHT });
  }
  for (const edge of edges) {
    if (nodeIds.has(edge.source) && nodeIds.has(edge.target)) graph.setEdge(edge.source, edge.target);
  }

  dagreLayout(graph);

  const positions = new Map<string, DagPosition>();
  for (const node of nodes) {
    const laidOut = graph.node(node.id);
    positions.set(node.id, { x: laidOut.x - DAG_NODE_WIDTH / 2, y: laidOut.y - DAG_NODE_HEIGHT / 2 });
  }
  return positions;
}
