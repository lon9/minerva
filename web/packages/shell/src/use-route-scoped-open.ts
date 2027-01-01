import { useCallback, useState } from "react";
import { useLocation } from "react-router-dom";

/**
 * An open/closed flag that resets to closed whenever the route changes, e.g. a mobile navigation drawer that
 * must not outlive the page a followed link or the browser Back button led to.
 *
 * The reset happens while rendering (React's "adjust state when a prop changes" pattern), so there is no
 * extra render with a stale open drawer and no effect to keep in sync.
 */
export function useRouteScopedOpen(): readonly [boolean, (open: boolean) => void] {
  const { pathname } = useLocation();
  const [state, setState] = useState({ open: false, pathname });

  if (state.pathname !== pathname) {
    setState({ open: false, pathname });
  }

  const setOpen = useCallback((open: boolean) => setState({ open, pathname }), [pathname]);
  return [state.pathname === pathname && state.open, setOpen];
}
