import { listDocs } from "@minerva/docs-content";
import { listOperatorDocs } from "@minerva/docs-content/operator";
import { DocsPortal } from "@minerva/shell";
import React, { useMemo } from "react";

/**
 * Documentation portal for Platform Operators (docs-portal-design.md
 * 4.3/5章): the tenant-facing docs (listDocs) plus the operator-only ones
 * (listOperatorDocs) - an Operator can do everything a Tenant User can plus Operator-only operations.
 */
export default function DocsFeature(): React.ReactElement {
  const entries = useMemo(() => [...listDocs(), ...listOperatorDocs()], []);
  return <DocsPortal entries={entries} />;
}
