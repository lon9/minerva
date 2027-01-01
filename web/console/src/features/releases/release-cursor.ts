// The Releases of several Applications are listed with one cursor each. The pager (useCursorPages)
// treats the cursor as an opaque string, so the per-Application cursors travel as one JSON object
// keyed by Application id. "" is the first page; an Application missing from a later cursor has no
// more pages and is not asked again.
export type ApplicationCursors = Readonly<Record<string, string>>;

export function decodeCursor(token: string): ApplicationCursors | null {
  if (token === "") return null;
  try {
    const parsed: unknown = JSON.parse(token);
    if (typeof parsed !== "object" || parsed === null) return {};
    return Object.fromEntries(
      Object.entries(parsed).filter((entry): entry is [string, string] => typeof entry[1] === "string"),
    );
  } catch {
    return {};
  }
}

export function encodeCursor(next: ApplicationCursors): string {
  return Object.keys(next).length === 0 ? "" : JSON.stringify(next);
}

/** The Applications to list for this cursor, each with the page token to send ("" for the first page). */
export function pagesToFetch(
  applicationIds: readonly string[],
  token: string,
): ReadonlyArray<{ applicationId: string; pageToken: string }> {
  const cursors = decodeCursor(token);
  if (cursors === null) return applicationIds.map((applicationId) => ({ applicationId, pageToken: "" }));
  return applicationIds
    .filter((applicationId) => cursors[applicationId])
    .map((applicationId) => ({ applicationId, pageToken: cursors[applicationId] }));
}
