import React from "react";
import { useLocation } from "react-router-dom";

/** If the page never changes the tab title (same title on both screens), announce the current one after this long. */
const FALLBACK_DELAY_MS = 1000;

/**
 * Announces a screen change to assistive technology (WCAG 4.1.3).
 *
 * A client-side route change moves no focus and loads no page, so nothing tells
 * a screen reader user that the content is now different. After each
 * navigation this reads out the next `document.title` (set by `PageHeader`),
 * through a polite live region. The first render is not announced.
 */
export function RouteAnnouncer(): React.ReactElement {
  const { pathname } = useLocation();
  const [message, setMessage] = React.useState("");
  // The page present at mount is not announced; only navigations away from it are.
  const lastPathname = React.useRef(pathname);

  React.useEffect(() => {
    if (lastPathname.current === pathname) return;
    lastPathname.current = pathname;
    const titleElement = document.querySelector("title");
    let announced = false;
    const announce = (): void => {
      if (announced) return;
      announced = true;
      setMessage(document.title);
    };
    const observer = new MutationObserver(announce);
    if (titleElement) observer.observe(titleElement, { childList: true, characterData: true, subtree: true });
    const timer = window.setTimeout(announce, FALLBACK_DELAY_MS);
    return () => {
      observer.disconnect();
      window.clearTimeout(timer);
    };
  }, [pathname]);

  return (
    <div data-testid="route-announcer" aria-live="polite" aria-atomic="true" className="sr-only">
      {message}
    </div>
  );
}
