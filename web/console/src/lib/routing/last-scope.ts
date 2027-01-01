const LAST_SCOPE_KEY = "minerva.lastScope";
const LAST_ENVIRONMENT_KEY_PREFIX = "minerva.lastEnvironment.";

export interface LastScope {
  /** Canonical `<name>-<id>` params, ready to put back into a URL. */
  org: string;
  project?: string;
}

// Everything here is a per-viewer convenience for the `/` redirect and the
// nav's Environment links; the URL stays the source of truth, so a blocked or
// corrupt store just means the picker is shown.

export function readLastScope(): LastScope | null {
  try {
    const raw = window.localStorage.getItem(LAST_SCOPE_KEY);
    if (!raw) return null;
    const parsed: unknown = JSON.parse(raw);
    if (typeof parsed !== "object" || parsed === null) return null;
    const { org, project } = parsed as Record<string, unknown>;
    if (typeof org !== "string" || org === "") return null;
    return typeof project === "string" && project !== "" ? { org, project } : { org };
  } catch {
    return null;
  }
}

export function rememberLastScope(scope: LastScope): void {
  try {
    window.localStorage.setItem(LAST_SCOPE_KEY, JSON.stringify(scope));
  } catch {
    // See above: not remembering is harmless.
  }
}

export function forgetLastScope(): void {
  try {
    window.localStorage.removeItem(LAST_SCOPE_KEY);
  } catch {
    // See above.
  }
}

export function readLastEnvironment(projectId: string): string | null {
  try {
    return window.localStorage.getItem(LAST_ENVIRONMENT_KEY_PREFIX + projectId) || null;
  } catch {
    return null;
  }
}

export function rememberLastEnvironment(projectId: string, envParam: string): void {
  try {
    window.localStorage.setItem(LAST_ENVIRONMENT_KEY_PREFIX + projectId, envParam);
  } catch {
    // See above.
  }
}
