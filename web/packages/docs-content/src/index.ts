import { type BodyLoaders, entriesFrom, mcpEntries } from "./shared";
import type { DocEntry, McpToolDescriptor } from "./types";

export type { Audience, DocEntry, McpToolDescriptor, Surface } from "./types";

// Vite's import.meta.glob bundles this content at each consuming app's (web/console,
// web/operator-console) build time - docs-content has no bundler of its own
// (docs-portal-design.md 2章's "ロジックを持たない"), so this only resolves when included in a
// Vite (or Vitest) build. The Markdown/text globs are lazy: each file becomes its own chunk that
// loadBody() fetches when the page is opened (the generated API reference alone is ~350KB).
//
// This module globs ONLY tenant-facing content: filtering in the UI would still ship operator docs to
// every tenant, so operator content lives in separate directories reachable only from ./operator.
const apiDocs = import.meta.glob("../generated/api/*.md", { query: "?raw", import: "default" }) as BodyLoaders;
const cliDocs = import.meta.glob("../generated/cli/*.md", { query: "?raw", import: "default" }) as BodyLoaders;
const sdkDocs = import.meta.glob("../generated/sdk/*.md", { query: "?raw", import: "default" }) as BodyLoaders;
const guideDocs = import.meta.glob("../content/*.md", { query: "?raw", import: "default" }) as BodyLoaders;
const mcpIndexFiles = import.meta.glob("../generated/mcp/tenant/index.json", { eager: true }) as Record<
  string,
  { default: { name: string }[] }
>;
const mcpToolLoaders = import.meta.glob("../generated/mcp/tenant/tools/*.json", { import: "default" }) as Record<
  string,
  () => Promise<McpToolDescriptor>
>;

/**
 * Tenant-facing docs (docs-portal-design.md 4.2), normalized into DocEntry. web/console shows exactly
 * this; web/operator-console shows this plus listOperatorDocs() from "@minerva/docs-content/operator".
 * - generated/api: the API reference without the *platform* protos (scripts/generate-api-docs.sh).
 * - generated/cli: one entry per file (the tenant `minerva` CLI).
 * - generated/sdk: one entry per tenant package doc (operator/*platform* packages are in sdk-operator).
 * - generated/mcp/tenant: one entry per tool whose operator_only is false.
 * - content: one entry per handwritten guide.
 */
export function listDocs(): DocEntry[] {
  return [
    ...entriesFrom(apiDocs, "api", "both"),
    ...entriesFrom(cliDocs, "cli", "both"),
    ...entriesFrom(sdkDocs, "sdk", "both"),
    ...entriesFrom(guideDocs, "guide", "both"),
    ...mcpEntries(mcpIndexFiles, mcpToolLoaders, "../generated/mcp/tenant/tools", "tenant"),
  ];
}
