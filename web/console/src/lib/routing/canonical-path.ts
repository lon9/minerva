type ScopeKey = "o" | "p" | "e";

// Scope segments only ever lead the path as key/value pairs: /o/:org/p/:project/e/:env/...
// (index 0 is the empty string before the first slash).
const SCOPE_KEY_INDEX: Record<ScopeKey, number> = { o: 1, p: 3, e: 5 };

/**
 * Swaps the value of one scope segment (`o`, `p` or `e`) in a pathname,
 * leaving the rest of the path untouched. Only the leading scope pairs are
 * considered, so a resource that happens to be named `e` is never mistaken
 * for the Environment. Returns the input unchanged when the segment is absent.
 */
export function replaceScopeSegment(pathname: string, key: ScopeKey, value: string): string {
  const segments = pathname.split("/");
  const index = SCOPE_KEY_INDEX[key];
  if (segments[index] !== key || segments[index + 1] === undefined) return pathname;
  return [...segments.slice(0, index + 1), value, ...segments.slice(index + 2)].join("/");
}

const DEFAULT_ENVIRONMENT_PAGE = "applications";

/**
 * The URL to land on after switching Environment from `pathname` (ADR-0124
 * Decision 3): the same kind of resource list in the new Environment. Anything
 * below the list is dropped because resource ids do not carry across
 * Environments; outside an Environment it opens Applications.
 */
export function switchEnvironmentPath(pathname: string, newEnvParam: string): string {
  const segments = pathname.split("/");
  const hasEnvironment = segments[5] === "e" && segments[6] !== undefined;
  const projectRoot = segments.slice(0, 5).join("/");
  const page = hasEnvironment && segments[7] ? segments[7] : DEFAULT_ENVIRONMENT_PAGE;
  return `${projectRoot}/e/${newEnvParam}/${page}`;
}
