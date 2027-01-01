import { Code, ConnectError } from "@connectrpc/connect";
import { NotFoundPage } from "@minerva/shell";
import { Skeleton } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React, { useEffect, useEffectEvent } from "react";
import { Navigate, Outlet, useLocation, useParams } from "react-router-dom";
import { useApiClients } from "../../lib/api-clients-context";
import { CurrentOrganizationProvider, useCurrentOrganization } from "../../lib/current-organization-context";
import { CurrentProjectProvider, useCurrentProject } from "../../lib/current-project-context";
import { replaceScopeSegment } from "../../lib/routing/canonical-path";
import { forgetLastScope, rememberLastEnvironment, rememberLastScope } from "../../lib/routing/last-scope";
import { formatScopedParam, parseScopedParam } from "../../lib/routing/scoped-id";
import { ForbiddenPage, LoadFailedPage } from "./error-pages";

const SCOPE_RETRY_LIMIT = 2;
const SCOPE_RETRY_DELAY_MS = 200;

interface ResolvedScope {
  id: string;
  name: string;
}

interface ScopeResolverProps {
  /** The `/o`, `/p` or `/e` segment this layout owns. */
  segment: "o" | "p" | "e";
  param: string | undefined;
  queryKey: ReadonlyArray<unknown>;
  /** Fetches the resource; resolves to null when it exists but is not part of the parent scope. */
  fetch: (id: string) => Promise<ResolvedScope | null>;
  /** Runs once the resource resolved and the URL is canonical. */
  onResolved?: (id: string) => void;
  children: (id: string) => React.ReactNode;
}

function errorCode(error: unknown): Code | undefined {
  return error instanceof ConnectError ? error.code : undefined;
}

/**
 * Resolves one `<name>-<id>` URL segment (ADR-0124 Decision 6): the id is
 * looked up (so a missing or foreign resource becomes 404/403), and a stale or
 * bare segment is replaced by the canonical form in place.
 */
function ScopeResolver({
  segment,
  param,
  queryKey,
  fetch,
  onResolved,
  children,
}: ScopeResolverProps): React.ReactElement {
  const location = useLocation();
  const id = parseScopedParam(param);

  const { data, error, isPending, refetch } = useQuery({
    queryKey: [...queryKey, id],
    queryFn: async () => await fetch(id as string),
    enabled: id !== null,
    // 404/403 are answers, not blips: retrying them would hold the error page back.
    retry: (failureCount, err) =>
      failureCount < SCOPE_RETRY_LIMIT && errorCode(err) !== Code.NotFound && errorCode(err) !== Code.PermissionDenied,
    retryDelay: SCOPE_RETRY_DELAY_MS,
  });

  const canonical = data ? formatScopedParam(data.name, data.id) : null;
  const resolvedId = canonical !== null && param === canonical ? data?.id : undefined;
  const code = errorCode(error);
  const gone = id === null || (data === null && !isPending) || code === Code.NotFound || code === Code.PermissionDenied;

  useEffect(() => {
    // A remembered scope that no longer resolves would send `/` into the same dead end again.
    if (gone) forgetLastScope();
  }, [gone]);

  // onResolved is a fresh closure each render; as an Effect Event it always sees the latest one without
  // making the effect re-fire. Resolution is keyed by the id alone.
  const notifyResolved = useEffectEvent((resolved: string) => onResolved?.(resolved));
  useEffect(() => {
    if (resolvedId !== undefined) notifyResolved(resolvedId);
  }, [resolvedId]);

  if (id === null) return <NotFoundPage />;
  if (isPending && !error) return <Skeleton className="m-8 h-8 w-64" />;
  if (error) {
    if (code === Code.NotFound) return <NotFoundPage />;
    if (code === Code.PermissionDenied) return <ForbiddenPage />;
    return <LoadFailedPage onRetry={() => void refetch()} />;
  }
  if (!data) return <NotFoundPage />;

  if (canonical !== null && param !== canonical) {
    const pathname = replaceScopeSegment(location.pathname, segment, canonical);
    return <Navigate to={{ pathname, search: location.search, hash: location.hash }} replace />;
  }
  return <>{children(data.id)}</>;
}

export function OrganizationScope(): React.ReactElement {
  const apiClients = useApiClients();
  const { org, project } = useParams();
  return (
    <ScopeResolver
      segment="o"
      param={org}
      // Descendant scopes remember themselves (their effects run first), so the
      // organization only records itself on organization-level routes.
      onResolved={() => {
        if (org && !project) rememberLastScope({ org });
      }}
      queryKey={["scope", "organization"]}
      fetch={async (id) => {
        const organization = await apiClients.organizationAdmin.getOrganization({ organizationId: id });
        return { id: organization.organizationId, name: organization.name };
      }}
    >
      {(organizationId) => (
        <CurrentOrganizationProvider organizationId={organizationId}>
          {/* Organization-level routes have no Project or Environment. */}
          <CurrentProjectProvider projectId="">
            <Outlet />
          </CurrentProjectProvider>
        </CurrentOrganizationProvider>
      )}
    </ScopeResolver>
  );
}

export function ProjectScope(): React.ReactElement {
  const apiClients = useApiClients();
  const { organizationId } = useCurrentOrganization();
  const { org, project } = useParams();
  return (
    <ScopeResolver
      segment="p"
      param={project}
      onResolved={() => {
        if (org && project) rememberLastScope({ org, project });
      }}
      queryKey={["scope", "project", organizationId]}
      fetch={async (id) => {
        const found = await apiClients.projectAdmin.getProject({ projectId: id });
        // A Project reached through another Organization's URL is not found,
        // not a redirect: the URL would otherwise name a pairing that doesn't exist.
        return found.organizationId === organizationId ? { id: found.projectId, name: found.name } : null;
      }}
    >
      {(projectId) => (
        <CurrentProjectProvider projectId={projectId}>
          <Outlet />
        </CurrentProjectProvider>
      )}
    </ScopeResolver>
  );
}

export function EnvironmentScope(): React.ReactElement {
  const apiClients = useApiClients();
  const { projectId } = useCurrentProject();
  const { env } = useParams();
  return (
    <ScopeResolver
      segment="e"
      param={env}
      onResolved={() => {
        if (env) rememberLastEnvironment(projectId, env);
      }}
      queryKey={["scope", "environment", projectId]}
      fetch={async (id) => {
        const found = await apiClients.projectAdmin.getEnvironment({ projectId, environmentId: id });
        return found.projectId === projectId ? { id: found.environmentId, name: found.name } : null;
      }}
    >
      {(environmentId) => (
        <CurrentProjectProvider projectId={projectId} environmentId={environmentId}>
          <Outlet />
        </CurrentProjectProvider>
      )}
    </ScopeResolver>
  );
}
