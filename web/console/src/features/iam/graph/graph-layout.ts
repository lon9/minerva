import { layout as dagreLayout, graphlib } from "@dagrejs/dagre";

export interface LayoutNode {
  id: string;
}

export interface LayoutEdge {
  source: string;
  target: string;
}

const LAYER_WIDTH = 320;
const ROW_HEIGHT = 96;

export interface Position {
  x: number;
  y: number;
}

// Estimated rendered footprint of an IamEntityNode (graph-model.ts renders
// its role badges into a 220px-wide area plus padding/border, at a typical
// one-to-two-badge-row height). Used both as the box dagre reserves per node
// and as the minimum gap the "no overlap" test in graph-layout.test.ts checks
// for, since the actual DOM size isn't known until render.
export const NODE_WIDTH = 240;
export const NODE_HEIGHT = 96;

const NODE_ROW_GAP = 48;
const NODE_COL_GAP = 96;
const COMPONENT_GAP_X = 96;
const COMPONENT_GAP_Y = 48;

// Lays nodes out left-to-right, parent-to-child: a group sits at the layer
// left of every entity that is a member of it (an edge's source is the
// group, its target is the member it contains — matching the rendered arrow
// direction, parent's right handle to child's left handle), so containers
// read as roots and their members cascade rightward, recursively for nested
// groups.
//
// `existingPositions` carries the coordinates already assigned to nodes from
// a prior call (e.g. the caller's current React state). Those nodes keep
// their exact position unchanged; only nodes missing from it get a freshly
// computed one, and that placement skips any row already taken by an
// existing node in the same layer. Without this, recomputing positions from
// scratch as the caller's node list grows across an effect's incremental
// data loads (the underlying use case here: IAM entity/membership queries
// resolving at different times) reassigns row indices from zero every time,
// so a newly-discovered node can land exactly on a row an earlier node
// already occupies.
export function computeLayeredPositions(
  nodes: LayoutNode[],
  edges: LayoutEdge[],
  existingPositions: Map<string, Position> = new Map(),
): Map<string, Position> {
  const parentIdsByTargetId = new Map<string, string[]>();
  for (const edge of edges) {
    parentIdsByTargetId.set(edge.target, [...(parentIdsByTargetId.get(edge.target) ?? []), edge.source]);
  }

  const layerById = new Map<string, number>();
  const resolving = new Set<string>();

  function layerOf(id: string): number {
    if (layerById.has(id)) return layerById.get(id) as number;
    if (resolving.has(id)) return 0;

    resolving.add(id);
    const parentIds = parentIdsByTargetId.get(id) ?? [];
    const layer = parentIds.length === 0 ? 0 : Math.max(...parentIds.map(layerOf)) + 1;
    resolving.delete(id);

    layerById.set(id, layer);
    return layer;
  }

  const nodeIdsByLayer = new Map<number, string[]>();
  for (const node of nodes) {
    const layer = layerOf(node.id);
    nodeIdsByLayer.set(layer, [...(nodeIdsByLayer.get(layer) ?? []), node.id]);
  }

  const positions = new Map<string, Position>(existingPositions);
  for (const [layer, nodeIds] of nodeIdsByLayer) {
    const occupiedRows = new Set<number>();
    for (const nodeId of nodeIds) {
      const existing = existingPositions.get(nodeId);
      if (existing) occupiedRows.add(Math.round(existing.y / ROW_HEIGHT));
    }

    let nextRow = 0;
    for (const nodeId of nodeIds) {
      if (existingPositions.has(nodeId)) continue;

      while (occupiedRows.has(nextRow)) nextRow++;
      occupiedRows.add(nextRow);
      positions.set(nodeId, { x: layer * LAYER_WIDTH, y: nextRow * ROW_HEIGHT });
      nextRow++;
    }
  }

  return positions;
}

// Groups nodes into weakly-connected components (ignoring edge direction),
// so each group hierarchy — and every entity with no group membership at
// all — is laid out as its own independent cluster.
function findConnectedComponents(nodes: LayoutNode[], edges: LayoutEdge[]): string[][] {
  const parentById = new Map<string, string>();
  for (const node of nodes) parentById.set(node.id, node.id);

  function find(id: string): string {
    let root = id;
    while (parentById.get(root) !== root) root = parentById.get(root) as string;
    while (parentById.get(id) !== root) {
      const next = parentById.get(id) as string;
      parentById.set(id, root);
      id = next;
    }
    return root;
  }

  for (const edge of edges) {
    if (!parentById.has(edge.source) || !parentById.has(edge.target)) continue;
    const rootA = find(edge.source);
    const rootB = find(edge.target);
    if (rootA !== rootB) parentById.set(rootA, rootB);
  }

  const idsByRoot = new Map<string, string[]>();
  for (const node of nodes) {
    const root = find(node.id);
    idsByRoot.set(root, [...(idsByRoot.get(root) ?? []), node.id]);
  }

  return [...idsByRoot.values()];
}

interface ComponentLayout {
  nodeIds: string[];
  positions: Map<string, Position>;
  width: number;
  height: number;
}

// Lays out one weakly-connected component with dagre (parent-to-child,
// left-to-right) and normalizes its coordinates to start at (0, 0), so the
// caller can freely place the resulting block anywhere on the canvas.
function layoutComponent(nodeIds: string[], edges: LayoutEdge[]): ComponentLayout {
  if (nodeIds.length === 1) {
    return {
      nodeIds,
      positions: new Map([[nodeIds[0], { x: 0, y: 0 }]]),
      width: NODE_WIDTH,
      height: NODE_HEIGHT,
    };
  }

  const graph = new graphlib.Graph();
  // "greedy" breaks the minimum set of edges needed to make the graph
  // acyclic before ranking (a group membership loop is invalid data, not
  // something the layout should hang on), then dagre still routes the
  // original edge for rendering.
  graph.setGraph({ rankdir: "LR", nodesep: NODE_ROW_GAP, ranksep: NODE_COL_GAP, acyclicer: "greedy" });
  graph.setDefaultEdgeLabel(() => ({}));

  const nodeIdSet = new Set(nodeIds);
  for (const id of nodeIds) graph.setNode(id, { width: NODE_WIDTH, height: NODE_HEIGHT });
  for (const edge of edges) {
    if (nodeIdSet.has(edge.source) && nodeIdSet.has(edge.target)) graph.setEdge(edge.source, edge.target);
  }

  dagreLayout(graph);

  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;
  const topLeftById = new Map<string, Position>();
  for (const id of nodeIds) {
    const laidOut = graph.node(id);
    const left = laidOut.x - laidOut.width / 2;
    const top = laidOut.y - laidOut.height / 2;
    topLeftById.set(id, { x: left, y: top });
    minX = Math.min(minX, left);
    minY = Math.min(minY, top);
    maxX = Math.max(maxX, left + laidOut.width);
    maxY = Math.max(maxY, top + laidOut.height);
  }

  const positions = new Map<string, Position>();
  for (const [id, pos] of topLeftById) {
    positions.set(id, { x: pos.x - minX, y: pos.y - minY });
  }

  return { nodeIds, positions, width: maxX - minX, height: maxY - minY };
}

// Full-graph auto-layout for the explicit "Auto Arrange" action: every
// node's position is recomputed from scratch (unlike computeLayeredPositions,
// which only fills in newly-discovered nodes so it doesn't disturb positions
// the user dragged). Each weakly-connected component — a group with its
// members, or a single unaffiliated entity — is laid out internally with
// dagre, then components are packed into a column-wrapping grid so many
// unrelated entities spread left-to-right across the canvas instead of
// piling into one long vertical column.
export function computeAutoArrangePositions(nodes: LayoutNode[], edges: LayoutEdge[]): Map<string, Position> {
  if (nodes.length === 0) return new Map();

  const components = findConnectedComponents(nodes, edges).map((nodeIds) => layoutComponent(nodeIds, edges));

  // Targets a roughly square grid of columns rather than a fixed
  // components-per-column cap: a fixed cap (e.g. 6) meant any graph with
  // that few disconnected components — a small/dev-sized org is easily in
  // that range — always rendered as a single tall column, since the cap was
  // never reached. Scaling the column count with sqrt(componentCount)
  // spreads even a handful of unrelated entities across both axes (e.g. 2
  // components sit side by side instead of stacked, 6 become a 3x2 grid).
  const targetColumnCount = Math.max(1, Math.ceil(Math.sqrt(components.length)));
  const componentsPerColumn = Math.max(1, Math.ceil(components.length / targetColumnCount));

  const columnWidths: number[] = [];
  components.forEach((component, index) => {
    const column = Math.floor(index / componentsPerColumn);
    columnWidths[column] = Math.max(columnWidths[column] ?? 0, component.width);
  });

  const columnXOffsets: number[] = [];
  let xCursor = 0;
  columnWidths.forEach((width, column) => {
    columnXOffsets[column] = xCursor;
    xCursor += width + COMPONENT_GAP_X;
  });

  const positions = new Map<string, Position>();
  const columnYCursors: number[] = [];
  components.forEach((component, index) => {
    const column = Math.floor(index / componentsPerColumn);
    const xOffset = columnXOffsets[column];
    const yOffset = columnYCursors[column] ?? 0;

    for (const [id, pos] of component.positions) {
      positions.set(id, { x: pos.x + xOffset, y: pos.y + yOffset });
    }

    columnYCursors[column] = yOffset + component.height + COMPONENT_GAP_Y;
  });

  return positions;
}
