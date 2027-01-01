/** One page of a List RPC: the items and the token of the next page ("" when last). */
export interface Page<T> {
  items: readonly T[];
  nextPageToken: string;
}

/**
 * Turns a `page_token`/`next_page_token` List RPC into a lazy async iterator
 * (docs/design/sdk-common-behavior.md section 7). The first call gets an empty token.
 * A fetch error ends the iteration; breaking out of the loop stops further fetches.
 */
export async function* paginate<T>(
  fetchPage: (pageToken: string) => Promise<Page<T>>,
): AsyncGenerator<T, void, undefined> {
  let pageToken = "";
  for (;;) {
    const page = await fetchPage(pageToken);
    yield* page.items;
    if (page.nextPageToken === "") return;
    pageToken = page.nextPageToken;
  }
}
