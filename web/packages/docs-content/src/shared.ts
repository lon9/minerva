import type { DocEntry, McpToolDescriptor } from "./types";

/** Lazy body loaders as import.meta.glob returns them, keyed by file path. */
export type BodyLoaders = Record<string, () => Promise<string>>;

/** Derives a readable title from a generated file's path, e.g. "minerva_iam_whoami.md" -> "minerva iam whoami". */
export function titleFromPath(path: string): string {
  const base = path.split("/").pop() ?? path;
  const stem = base.replace(/\.(md|txt)$/, "");
  return stem.replace(/_/g, " ");
}

export function entriesFrom(
  docs: BodyLoaders,
  surface: DocEntry["surface"],
  audience: DocEntry["audience"],
): DocEntry[] {
  return Object.entries(docs).map(([path, loadBody]) => ({
    surface,
    audience,
    title: titleFromPath(path),
    loadBody,
  }));
}

function mcpToolBody(tool: McpToolDescriptor): string {
  return [
    `# ${tool.name}`,
    "",
    tool.description,
    "",
    `- Destructive: ${tool.destructive ? "yes" : "no"}`,
    "",
    "## Input schema",
    "",
    "```json",
    JSON.stringify(tool.input_schema, null, 2),
    "```",
  ].join("\n");
}

/**
 * One entry per tool in an audience's mcp/<audience>/index.json. The listing needs only each tool's name
 * up front; the full descriptor (input schema included) is loaded when its page is opened.
 */
export function mcpEntries(
  indexFiles: Record<string, { default: { name: string }[] }>,
  toolLoaders: Record<string, () => Promise<McpToolDescriptor>>,
  toolsDir: string,
  audience: DocEntry["audience"],
): DocEntry[] {
  const indexPath = Object.keys(indexFiles).find((p) => p.endsWith("index.json"));
  const tools = indexPath ? indexFiles[indexPath].default : [];
  return tools.map((tool) => {
    const loadTool = toolLoaders[`${toolsDir}/${tool.name}.json`];
    return {
      surface: "mcp",
      audience,
      title: tool.name,
      loadBody: async () => mcpToolBody(await loadTool()),
    };
  });
}
