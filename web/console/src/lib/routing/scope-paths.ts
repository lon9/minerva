import { useParams } from "react-router-dom";

export interface ScopeParams {
  org?: string;
  project?: string;
  env?: string;
}

export interface ScopePaths {
  /** `/o/:org[/sub]`, or `/o` (the Organization picker) outside an Organization. */
  organization: (sub?: string) => string;
  /** `/o/:org/p/:project[/sub]`; the Organization root outside a Project. */
  project: (sub?: string) => string;
  /** `/o/:org/p/:project/e/:env[/sub]`; the Project root outside an Environment. */
  environment: (sub?: string) => string;
}

function join(base: string, sub: string | undefined): string {
  const trimmed = sub?.replace(/^\/+/, "") ?? "";
  return trimmed === "" ? base : `${base}/${trimmed}`;
}

/**
 * Builds in-app links relative to the scope the URL is in. A link to a scope
 * the URL has not entered degrades to the nearest scope that exists instead of
 * producing a half-formed path.
 */
export function buildScopePaths({ org, project, env }: ScopeParams): ScopePaths {
  const orgRoot = org ? `/o/${org}` : "/o";
  const projectRoot = org && project ? `${orgRoot}/p/${project}` : null;
  const envRoot = projectRoot && env ? `${projectRoot}/e/${env}` : null;
  return {
    organization: (sub) => join(orgRoot, org ? sub : undefined),
    project: (sub) => join(projectRoot ?? orgRoot, projectRoot ? sub : undefined),
    environment: (sub) => join(envRoot ?? projectRoot ?? orgRoot, envRoot ? sub : undefined),
  };
}

export function useScopePaths(): ScopePaths {
  const { org, project, env } = useParams();
  return buildScopePaths({ org, project, env });
}
