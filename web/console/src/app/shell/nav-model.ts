import type { NavGroup, NavItem } from "@minerva/shell";
import type { ScopePaths } from "../../lib/routing/scope-paths";

export interface NavContext {
  hasProject: boolean;
  /** The `<name>-<id>` Environment param to link environment-scoped pages through, or null if the Project has none. */
  environmentParam: string | null;
  /** The installation has the manifest service (ADR-0179). */
  hasManifest?: boolean;
}

/**
 * The left navigation for the scope the URL is in (ADR-0124). Organization
 * level shows the Organization's own pages; inside a Project the pages are
 * grouped by concern, and Environment-scoped ones are linked through the
 * current (or last used) Environment.
 */
export function buildNavigation(
  paths: ScopePaths,
  { hasProject, environmentParam, hasManifest = false }: NavContext,
): NavGroup[] {
  if (!paths.organization().startsWith("/o/")) return [];

  if (!hasProject) {
    return [
      {
        id: "organization",
        labelKey: "nav.group.organization",
        items: [
          { id: "projects", labelKey: "nav.projects", to: paths.organization(), end: true },
          { id: "orgMembers", labelKey: "nav.orgMembers", to: paths.organization("members") },
          { id: "orgAi", labelKey: "nav.orgAi", to: paths.organization("ai") },
        ],
      },
    ];
  }

  const envPaths = environmentParam
    ? (sub: string, _id: string) => paths.project(`e/${environmentParam}/${sub}`)
    : (_sub: string, id: string) => paths.project(`no-environment/${id}`);
  const env = (id: string, to: string): NavItem => ({
    id,
    labelKey: `nav.${id}`,
    to: envPaths(to, id),
    environmentScoped: true,
  });
  const project = (id: string, sub: string, extra: Partial<NavItem> = {}): NavItem => ({
    id,
    labelKey: `nav.${id}`,
    to: paths.project(sub),
    ...extra,
  });

  return [
    {
      id: "overview",
      labelKey: "nav.group.overview",
      items: [
        project("dashboard", "", { end: true }),
        project("environments", "environments"),
        project("tasks", "tasks"),
        ...(hasManifest ? [project("manifests", "manifests")] : []),
      ],
    },
    {
      id: "compute",
      labelKey: "nav.group.compute",
      items: [
        env("applications", "applications"),
        env("functions", "functions"),
        env("jobs", "jobs"),
        env("workspaces", "workspaces"),
        env("builds", "builds"),
        env("releases", "releases"),
        env("configs", "configs"),
        env("gitCredentials", "git-credentials"),
        project("registry", "registry"),
      ],
    },
    {
      id: "data",
      labelKey: "nav.group.data",
      items: [
        env("databases", "databases"),
        env("kv", "kv"),
        env("volumes", "volumes"),
        project("storage", "storage"),
        project("secrets", "secrets"),
      ],
    },
    {
      id: "messaging",
      labelKey: "nav.group.messaging",
      items: [project("pubsub", "pubsub")],
    },
    {
      id: "access",
      labelKey: "nav.group.access",
      items: [
        project("accessRequests", "iam/access-requests"),
        project("serviceAccounts", "iam/service-accounts"),
        project("groups", "iam/groups"),
        project("roles", "iam/roles"),
        project("roleBindings", "iam/role-bindings"),
        project("iamGraph", "iam/graph"),
      ],
    },
    {
      id: "observability",
      labelKey: "nav.group.observability",
      items: [project("audit", "audit"), project("usage", "usage"), project("notifications", "notifications")],
    },
    {
      id: "settings",
      labelKey: "nav.group.settings",
      items: [project("ai", "ai"), project("services", "services")],
    },
  ];
}
