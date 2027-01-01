import { type ApiClients, createApiClients, createTransport } from "@minerva/api-client";
import { createAuthInterceptor, createTokenRefresher, tokenStore, useAuth } from "@minerva/auth";
import { useTranslation } from "@minerva/i18n";
import { flattenNavigation, RouteAnnouncer, RouteFallback, SideNav, useRouteScopedOpen } from "@minerva/shell";
import { CommandPalette, PageTitleSuffixProvider, Sheet, useCommandPaletteShortcut } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React, { Suspense, useMemo, useRef, useState } from "react";
import { Outlet, useLocation, useNavigate, useParams } from "react-router-dom";
import { useManifestAvailable } from "../../features/manifests/use-manifest-available";
import { ApiClientsProvider, useApiClients } from "../../lib/api-clients-context";
import { CurrentOrganizationProvider } from "../../lib/current-organization-context";
import { CurrentProjectProvider } from "../../lib/current-project-context";
import { buildScopePaths } from "../../lib/routing/scope-paths";
import { nameFromScopedParam, parseScopedParam } from "../../lib/routing/scoped-id";
import { getRuntimeConfig } from "../../lib/runtime-config";
import { type RefreshSession, SessionRefreshProvider } from "../../lib/session-refresh-context";
import { buildCommandItems } from "./command-items";
import { buildNavigation } from "./nav-model";
import { Topbar } from "./topbar";
import { useApplicationResources } from "./use-application-resources";
import { useDatabaseResources } from "./use-database-resources";
import { useFunctionResources } from "./use-function-resources";
import { useNavEnvironment } from "./use-nav-environment";
import { useProjectResources } from "./use-project-resources";

/** One ApiClients for the whole shell; the ref keeps the interceptor reading the live auth state. */
function useShellApiClients(): { apiClients: ApiClients; refreshSession: RefreshSession } {
  const auth = useAuth();
  const authRef = useRef(auth);
  authRef.current = auth;
  return useMemo(() => {
    const config = getRuntimeConfig();
    // One refresher for the interceptor and for screens that renew on demand,
    // so both share its single-flight.
    const refreshSession = createTokenRefresher({
      hydraPublicUrl: config.hydraPublicUrl,
      clientId: config.hydraClientId,
      redirectUri: config.redirectUri,
      tokenStore,
    });
    const interceptor = createAuthInterceptor({
      getAccessToken: () => authRef.current.getAccessToken(),
      getRefreshToken: () => authRef.current.getRefreshToken(),
      getExpiresAt: () => authRef.current.getExpiresAt(),
      refreshTokens: refreshSession,
    });
    const apiClients = createApiClients(createTransport({ baseUrl: config.apiBaseUrl, interceptors: [interceptor] }));
    return { apiClients, refreshSession };
  }, []);
}

/**
 * AppShell is the common layout for every signed-in page (ADR-0124): top bar
 * with the scope breadcrumb, a scope-aware left nav (a drawer on narrow
 * screens) and the ⌘K palette. Scope itself comes from the URL; outside any
 * scope (the Organization picker, the GitHub callback) Organization and
 * Project are empty.
 */
export function AppShell(): React.ReactElement {
  const { apiClients, refreshSession } = useShellApiClients();
  return (
    <SessionRefreshProvider refresh={refreshSession}>
      <ApiClientsProvider apiClients={apiClients}>
        <CurrentOrganizationProvider organizationId="">
          <CurrentProjectProvider projectId="">
            <ShellLayout apiClients={apiClients} />
          </CurrentProjectProvider>
        </CurrentOrganizationProvider>
      </ApiClientsProvider>
    </SessionRefreshProvider>
  );
}

function ShellLayout({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { pathname } = useLocation();
  const { org, project, env } = useParams();
  // A followed link or the browser Back button both end up here: the drawer should not outlive the page it led to.
  const [menuOpen, setMenuOpen] = useRouteScopedOpen();
  const [paletteOpen, setPaletteOpen] = useState(false);
  useCommandPaletteShortcut(setPaletteOpen);

  const organizationId = parseScopedParam(org) ?? "";
  const projectId = parseScopedParam(project) ?? "";
  const environmentParam = useNavEnvironment({ projectId, urlEnvParam: env });
  const paths = useMemo(() => buildScopePaths({ org, project, env }), [org, project, env]);
  const { available: hasManifest } = useManifestAvailable(apiClients, projectId);
  const groups = useMemo(
    () => buildNavigation(paths, { hasProject: project !== undefined, environmentParam, hasManifest }),
    [paths, project, environmentParam, hasManifest],
  );

  const nav = <SideNav groups={groups} onNavigate={() => setMenuOpen(false)} />;
  // Tab titles read "<screen> · <project> · minerva" so several open Projects can be told apart.
  const projectName = project !== undefined ? nameFromScopedParam(project) : "";
  const titleSuffix = projectName ? `${projectName} · ${t("shell.productName")}` : t("shell.productName");

  return (
    <PageTitleSuffixProvider suffix={titleSuffix}>
      <div className="flex h-screen flex-col bg-background text-foreground">
        <RouteAnnouncer />
        <a
          href="#main"
          className="sr-only focus:not-sr-only focus:absolute focus:left-2 focus:top-2 focus:z-50 focus:rounded focus:bg-background focus:px-3 focus:py-2"
        >
          {t("shell.skipToContent")}
        </a>
        <Topbar
          apiClients={apiClients}
          onOpenMenu={() => setMenuOpen(true)}
          onOpenPalette={() => setPaletteOpen(true)}
        />
        <div className="flex min-h-0 flex-1">
          {groups.length > 0 && (
            <aside className="hidden w-64 shrink-0 overflow-y-auto border-r border-border md:block">{nav}</aside>
          )}
          <main id="main" tabIndex={-1} className="relative min-w-0 flex-1 overflow-auto focus:outline-none">
            <Suspense fallback={<RouteFallback />}>
              <Outlet />
            </Suspense>
          </main>
        </div>
        <Sheet
          open={menuOpen}
          onOpenChange={setMenuOpen}
          title={t("shell.mainNavigation")}
          closeLabel={t("shell.closeMenu")}
        >
          <div className="pt-10">{nav}</div>
        </Sheet>
        <ScopedCommandPalette
          open={paletteOpen}
          onOpenChange={setPaletteOpen}
          organizationId={organizationId}
          projectId={projectId}
          environmentId={parseScopedParam(env) ?? ""}
          applicationsPath={paths.environment("applications")}
          functionsPath={paths.environment("functions")}
          databasesPath={paths.environment("databases")}
          projectPath={paths.project}
          pages={flattenNavigation(groups)}
          organizationRoot={paths.organization()}
          pathname={pathname}
          go={navigate}
        />
      </div>
    </PageTitleSuffixProvider>
  );
}

interface ScopedCommandPaletteProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  organizationId: string;
  projectId: string;
  environmentId: string;
  /** `/e/:env/applications`, the base for application links. */
  applicationsPath: string;
  /** `/e/:env/functions`, the base for function links. */
  functionsPath: string;
  /** `/e/:env/databases`, the base for database links. */
  databasesPath: string;
  /** `/o/:org/p/:project/<sub>`, the base for Project-scoped resource links. */
  projectPath: (sub: string) => string;
  pages: ReturnType<typeof flattenNavigation>;
  organizationRoot: string;
  pathname: string;
  go: (to: string) => void;
}

/** The palette loads its scope lists only once it has been opened. */
function ScopedCommandPalette(props: ScopedCommandPaletteProps): React.ReactElement {
  const {
    open,
    onOpenChange,
    organizationId,
    projectId,
    environmentId,
    applicationsPath,
    functionsPath,
    databasesPath,
    projectPath,
    pages,
    organizationRoot,
    pathname,
    go,
  } = props;
  const { t } = useTranslation();
  const apiClients = useApiClients();

  const organizations = useQuery({
    queryKey: ["switcher", "organizations"],
    queryFn: async () => (await apiClients.organizationAdmin.listOrganizations({})).organizations,
    enabled: open,
  });
  const projects = useQuery({
    queryKey: ["switcher", "projects", organizationId],
    queryFn: async () => (await apiClients.projectAdmin.listProjects({ organizationId })).projects,
    enabled: open && organizationId !== "",
  });
  const environments = useQuery({
    queryKey: ["switcher", "environments", projectId],
    queryFn: async () => (await apiClients.projectAdmin.listEnvironments({ projectId })).environments,
    enabled: open && projectId !== "",
  });

  const applicationResources = useApplicationResources({
    apiClients,
    enabled: open,
    projectId,
    environmentId,
    applicationsPath,
    label: (name) => `${t("nav.applications")}: ${name}`,
  });

  const functionResources = useFunctionResources({
    apiClients,
    enabled: open,
    projectId,
    environmentId,
    functionsPath,
    label: (name) => `${t("nav.functions")}: ${name}`,
  });

  const databaseResources = useDatabaseResources({
    apiClients,
    enabled: open,
    projectId,
    environmentId,
    databasesPath,
    label: (name) => `${t("nav.databases")}: ${name}`,
  });

  const projectResources = useProjectResources({
    apiClients,
    enabled: open,
    projectId,
    paths: projectPath,
    labels: {
      repository: (name) => `${t("nav.registry")}: ${name}`,
      bucket: (name) => `${t("nav.storage")}: ${name}`,
      topic: (name) => `${t("nav.pubsub")}: ${name}`,
      serviceAccount: (name) => `${t("nav.serviceAccounts")}: ${name}`,
    },
  });

  const items = buildCommandItems({
    pages,
    pageLabel: (page) => t(page.labelKey),
    organizations: (organizations.data ?? []).map(({ organizationId, name }) => ({ id: organizationId, name })),
    projects: (projects.data ?? []).map(({ projectId, name }) => ({ id: projectId, name })),
    environments: (environments.data ?? []).map(({ environmentId, name }) => ({ id: environmentId, name })),
    resources: [...applicationResources, ...functionResources, ...databaseResources, ...projectResources],
    pathname,
    organizationRoot,
    labels: {
      pages: t("shell.pages"),
      scopes: t("shell.scopes"),
      organization: (name) => `${t("shell.organization")}: ${name}`,
      project: (name) => `${t("shell.project")}: ${name}`,
      environment: (name) => `${t("shell.environment")}: ${name}`,
      resources: t("shell.resources"),
    },
    go,
  });

  return (
    <CommandPalette
      open={open}
      onOpenChange={onOpenChange}
      items={items}
      title={t("shell.commandPalette")}
      placeholder={t("shell.commandPlaceholder")}
      emptyLabel={t("shell.commandEmpty")}
    />
  );
}
