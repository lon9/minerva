import { type BodyLoaders, entriesFrom, mcpEntries } from "./shared";
import type { DocEntry, McpToolDescriptor } from "./types";

// Operator-only content. Only web/operator-console imports this module, so none of it reaches the
// tenant Web Console bundle (see the note in ./index.ts).
const apiDocs = import.meta.glob("../generated/api-operator/*.md", { query: "?raw", import: "default" }) as BodyLoaders;
const cliOperatorDocs = import.meta.glob("../generated/cli-operator/*.md", {
  query: "?raw",
  import: "default",
}) as BodyLoaders;
const sdkDocs = import.meta.glob("../generated/sdk-operator/*.md", { query: "?raw", import: "default" }) as BodyLoaders;
const guideDocs = import.meta.glob("../content-operator/*.md", { query: "?raw", import: "default" }) as BodyLoaders;
const mcpIndexFiles = import.meta.glob("../generated/mcp/operator/index.json", { eager: true }) as Record<
  string,
  { default: { name: string }[] }
>;
const mcpToolLoaders = import.meta.glob("../generated/mcp/operator/tools/*.json", { import: "default" }) as Record<
  string,
  () => Promise<McpToolDescriptor>
>;

/**
 * Operator-facing docs, all audience "operator": the platform-protos API reference, the
 * `minerva-operator` CLI, the operator/*platform* SDK packages, operator-only MCP tools and guides.
 */
export function listOperatorDocs(): DocEntry[] {
  return [
    ...entriesFrom(apiDocs, "api", "operator"),
    ...entriesFrom(cliOperatorDocs, "cli-operator", "operator"),
    ...entriesFrom(sdkDocs, "sdk", "operator"),
    ...entriesFrom(guideDocs, "guide", "operator"),
    ...mcpEntries(mcpIndexFiles, mcpToolLoaders, "../generated/mcp/operator/tools", "operator"),
  ];
}
