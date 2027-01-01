import { useState } from "react";

interface PageState {
  filterKey: string;
  token: string;
  history: readonly string[];
}

export interface CursorPages {
  /** Cursor of the page being shown ("" for the first). */
  token: string;
  canGoBack: boolean;
  goNext: (nextToken: string) => void;
  goPrevious: () => void;
}

/**
 * Pager state for APIs that page with opaque cursors. The cursor is kept next
 * to the filters it belongs to, so changing any filter starts over from the
 * first page.
 */
export function useCursorPages(filterKey: string): CursorPages {
  const [state, setState] = useState<PageState>({ filterKey: "", token: "", history: [] });
  const page = state.filterKey === filterKey ? state : { filterKey, token: "", history: [] };
  return {
    token: page.token,
    canGoBack: page.history.length > 0,
    goNext: (nextToken) => {
      if (nextToken) setState({ filterKey, token: nextToken, history: [...page.history, page.token] });
    },
    goPrevious: () => setState({ filterKey, token: page.history.at(-1) ?? "", history: page.history.slice(0, -1) }),
  };
}
