import type { NavItem } from "@minerva/shell";
import type { CommandItem } from "@minerva/ui";
import { switchEnvironmentPath } from "../../lib/routing/canonical-path";
import { formatScopedParam } from "../../lib/routing/scoped-id";

interface Named {
  id: string;
  name: string;
}

/** A searchable resource of the current scope and the page it opens. */
export interface CommandResource {
  id: string;
  label: string;
  keywords?: readonly string[];
  to: string;
}

interface CommandItemsInput {
  pages: readonly NavItem[];
  pageLabel: (item: NavItem) => string;
  organizations: readonly Named[];
  projects: readonly Named[];
  environments: readonly Named[];
  /** Resources of the current Environment (Applications, ...), found by name. */
  resources?: readonly CommandResource[];
  pathname: string;
  /** `/o/:org`, the base for project switches. */
  organizationRoot: string;
  labels: {
    pages: string;
    scopes: string;
    organization: (name: string) => string;
    project: (name: string) => string;
    environment: (name: string) => string;
    resources: string;
  };
  go: (to: string) => void;
}

/**
 * Items for the ⌘K palette: every page of the current scope, plus the scopes
 * one can jump to, and the resources that have a detail route to land on.
 */
export function buildCommandItems(input: CommandItemsInput): CommandItem[] {
  const {
    pages,
    pageLabel,
    organizations,
    projects,
    environments,
    resources = [],
    pathname,
    organizationRoot,
    labels,
    go,
  } = input;

  const pageItems = pages.map<CommandItem>((page) => ({
    id: `page:${page.id}`,
    label: pageLabel(page),
    group: labels.pages,
    onSelect: () => go(page.to),
  }));

  const scopeItems: CommandItem[] = [
    ...organizations.map<CommandItem>((org) => ({
      id: `org:${org.id}`,
      label: labels.organization(org.name),
      group: labels.scopes,
      keywords: [org.name, "organization"],
      onSelect: () => go(`/o/${formatScopedParam(org.name, org.id)}`),
    })),
    ...projects.map<CommandItem>((project) => ({
      id: `project:${project.id}`,
      label: labels.project(project.name),
      group: labels.scopes,
      keywords: [project.name, "project"],
      onSelect: () => go(`${organizationRoot}/p/${formatScopedParam(project.name, project.id)}`),
    })),
    ...environments.map<CommandItem>((env) => ({
      id: `env:${env.id}`,
      label: labels.environment(env.name),
      group: labels.scopes,
      keywords: [env.name, "environment"],
      onSelect: () => go(switchEnvironmentPath(pathname, formatScopedParam(env.name, env.id))),
    })),
  ];

  const resourceItems = resources.map<CommandItem>((resource) => ({
    id: resource.id,
    label: resource.label,
    group: labels.resources,
    keywords: resource.keywords ? [...resource.keywords] : undefined,
    onSelect: () => go(resource.to),
  }));

  return [...pageItems, ...resourceItems, ...scopeItems];
}
