import React from "react";

// Reserved label written by `minerva apply` (ADR-0130 decision 16). It is the only label
// the server accepts, so the console only displays it; there is no editing UI.
export const MANAGED_BY_LABEL = "paas.dev/managed-by";

export function managerOf(labels: Readonly<Record<string, string>> | undefined): string | undefined {
  const manager = labels?.[MANAGED_BY_LABEL];
  return manager === undefined || manager === "" ? undefined : manager;
}

export function ManagedBy({ labels }: { labels: Readonly<Record<string, string>> | undefined }): React.ReactElement {
  const manager = managerOf(labels);
  if (manager === undefined) {
    return <span className="text-muted-foreground">—</span>;
  }
  return <span className="font-mono">{manager}</span>;
}
