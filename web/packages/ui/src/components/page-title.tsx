import * as React from "react";

const DEFAULT_SUFFIX = "minerva";
const TITLE_SEPARATOR = " · ";

const PageTitleSuffixContext = React.createContext<string>(DEFAULT_SUFFIX);

/** Supplies the trailing part of the tab title (for example "shop · minerva"). */
function PageTitleSuffixProvider({ suffix, children }: { suffix: string; children: React.ReactNode }) {
  return <PageTitleSuffixContext.Provider value={suffix}>{children}</PageTitleSuffixContext.Provider>;
}

/**
 * Sets `document.title` to "<page> · <suffix>" while the page is mounted, so
 * tabs, history entries and screen readers can tell screens apart (WCAG 2.4.2).
 * Non-text titles (elements) are ignored: the previous title stays.
 */
function usePageTitle(title: React.ReactNode): void {
  const suffix = React.useContext(PageTitleSuffixContext);
  const text = typeof title === "string" || typeof title === "number" ? String(title) : "";
  React.useEffect(() => {
    if (text === "") return;
    document.title = `${text}${TITLE_SEPARATOR}${suffix}`;
  }, [text, suffix]);
}

export { PageTitleSuffixProvider, usePageTitle };
