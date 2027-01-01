const UUID_PATTERN = "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}";
// Ids from pkg/workloadid: "<prefix>-<10 chars of [a-z0-9]>" (Application, Function, Database, ...).
const WORKLOAD_ID_PATTERN = "(?:app|rel|bld|job|fnv|fn|db|kv|gcr|sec)-[a-z0-9]{10}";
const TRAILING_ID = new RegExp(`(?:^|-)(${UUID_PATTERN}|${WORKLOAD_ID_PATTERN})$`, "i");
const UNSAFE_CHARS = /[^A-Za-z0-9._]+/g;
const EDGE_DASHES = /^-+|-+$/g;

/**
 * Builds the `<name>-<id>` path segment (ADR-0124 Decision 6). The name is for
 * humans reading the link; the trailing full id is what resolves the resource,
 * so a rename never breaks an old link.
 */
export function formatScopedParam(name: string, id: string): string {
  const safeName = name.replace(UNSAFE_CHARS, "-").replace(EDGE_DASHES, "");
  return safeName === "" ? id : `${safeName}-${id}`;
}

/** Extracts the id from a `<name>-<id>` (or bare id) segment; null when it does not end in one. */
export function parseScopedParam(param: string | undefined): string | null {
  const match = param ? TRAILING_ID.exec(param) : null;
  return match ? match[1].toLowerCase() : null;
}

/** The human-readable part of a `<name>-<id>` segment, for labels that must render before any RPC returns. */
export function nameFromScopedParam(param: string | undefined): string {
  const id = parseScopedParam(param);
  return param && id ? param.slice(0, param.length - id.length).replace(/-$/, "") : "";
}
