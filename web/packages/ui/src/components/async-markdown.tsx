import * as React from "react";
import { Markdown } from "./markdown";
import { Skeleton } from "./skeleton";

export interface AsyncMarkdownProps {
  /** Resolves the Markdown source; a new function identity means a different page and reloads. */
  load: () => Promise<string>;
  /** Shown (as an alert) when `load` rejects, e.g. a lazy chunk failing to download. */
  errorMessage: string;
  className?: string;
  /** Passed to Markdown: set only for first-party sources such as the bundled docs. */
  trusted?: boolean;
}

type LoadState =
  | { load: AsyncMarkdownProps["load"]; status: "ready"; body: string }
  | { load: AsyncMarkdownProps["load"]; status: "error" };

/** Markdown whose source is fetched on demand, so large docs stay out of the initial bundle. */
export function AsyncMarkdown({ load, errorMessage, className, trusted }: AsyncMarkdownProps): React.ReactElement {
  const [state, setState] = React.useState<LoadState | null>(null);

  React.useEffect(() => {
    let cancelled = false;
    load().then(
      (body) => !cancelled && setState({ load, status: "ready", body }),
      () => !cancelled && setState({ load, status: "error" }),
    );
    return () => {
      cancelled = true;
    };
  }, [load]);

  // A result for an earlier `load` is stale: show the placeholder instead of the previous page.
  const current = state?.load === load ? state : null;
  if (current?.status === "ready") return <Markdown body={current.body} className={className} trusted={trusted} />;
  if (current?.status === "error")
    return (
      <p role="alert" className="text-sm text-destructive">
        {errorMessage}
      </p>
    );
  return (
    <div aria-busy="true" className="space-y-3">
      <Skeleton className="h-8 w-1/3" />
      <Skeleton className="h-4 w-full" />
      <Skeleton className="h-4 w-5/6" />
    </div>
  );
}
