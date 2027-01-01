import React from "react";

export type Scope = "organization" | "project" | "environment";

const SCOPE_LABELS: Record<Scope, string> = {
  organization: "an organization",
  project: "a project",
  environment: "an environment",
};

/** Tells the user which sidebar selection a page needs before it can show anything. */
export function ScopeRequired({ scope, purpose }: { scope: Scope; purpose: string }): React.ReactElement {
  return (
    <p className="text-muted-foreground">
      Select {SCOPE_LABELS[scope]} in the sidebar to {purpose}.
    </p>
  );
}

export function NoEnvironments(): React.ReactElement {
  return (
    <p className="text-muted-foreground">This project has no environments yet; create one on the Environments page.</p>
  );
}

/** Names the Environment a page is operating on, now that pages no longer carry their own selector. */
export function CurrentEnvironmentLine({ name }: { name: string | undefined }): React.ReactElement | null {
  if (!name) return null;
  return (
    <p className="-mt-4 mb-6 text-sm text-muted-foreground">
      Environment: <strong className="text-foreground">{name}</strong> (change it in the sidebar)
    </p>
  );
}
