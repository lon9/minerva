import { listDocs } from "@minerva/docs-content";
import { DocsPortal } from "@minerva/shell";
import React, { useMemo } from "react";

/**
 * Documentation portal for Tenant Users: everything listDocs() returns - the
 * docs-content package ships only tenant-facing content to this bundle (the
 * minerva-operator CLI, ADR-0036's operator_only MCP tools, etc. live behind
 * "@minerva/docs-content/operator", which this app never imports).
 */
export default function DocsFeature(): React.ReactElement {
  const entries = useMemo(() => listDocs(), []);
  return <DocsPortal entries={entries} />;
}
