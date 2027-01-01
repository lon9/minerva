const SHORT_ID_LENGTH = 8;

/** The leading characters of a resource id: enough to tell same-named resources apart in a dialog. */
export function shortId(id: string): string {
  return id.slice(0, SHORT_ID_LENGTH);
}

/** "name (ab12cd34)": a resource name followed by its short id, for deletion confirmations. */
export function nameWithShortId(name: string, id: string): string {
  return `${name} (${shortId(id)})`;
}
