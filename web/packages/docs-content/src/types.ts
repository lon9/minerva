// Common types for docs-content's generated/content data (docs-portal-design.md 4.2).

export type Audience = "tenant" | "operator";

export type Surface = "api" | "cli" | "cli-operator" | "mcp" | "sdk" | "guide";

export interface DocEntry {
  surface: Surface;
  /** "both" for content with no audience-specific restriction (API/CLI Markdown, SDK, guides). */
  audience: Audience | "both";
  title: string;
  /**
   * Resolves the Markdown (or, for surface "mcp", a single tool's schema rendered as Markdown).
   * Loaded on demand so the generated reference docs stay out of the initial bundle.
   */
  loadBody: () => Promise<string>;
}

/**
 * The JSON shape services/mcp-adapter/cmd/mcp-docgen writes to
 * generated/mcp/tools/<name>.json, mirroring protomcp.ToolDescriptor's
 * JSON tags.
 */
export interface McpToolDescriptor {
  name: string;
  description: string;
  input_schema: unknown;
  destructive: boolean;
  operator_only: boolean;
}

/** One generated/mcp/index.json element: just what the docs listing needs. */
export interface McpIndexEntry {
  name: string;
  operator_only: boolean;
}
