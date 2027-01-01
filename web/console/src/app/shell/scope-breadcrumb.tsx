import { useTranslation } from "@minerva/i18n";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React, { useState } from "react";
import { Link, useLocation, useNavigate, useParams } from "react-router-dom";
import { useApiClients } from "../../lib/api-clients-context";
import { switchEnvironmentPath } from "../../lib/routing/canonical-path";
import { buildScopePaths } from "../../lib/routing/scope-paths";
import { formatScopedParam, nameFromScopedParam, parseScopedParam } from "../../lib/routing/scoped-id";

interface SwitcherOption {
  id: string;
  name: string;
  to: string;
}

interface ScopeSwitcherProps {
  /** Readable name taken from the URL, so the trigger renders before any RPC returns. */
  currentName: string;
  currentId: string | null;
  switchLabel: string;
  emptyLabel: string;
  allLabel: string;
  allTo: string;
  queryKey: ReadonlyArray<unknown>;
  load: () => Promise<Array<{ id: string; name: string }>>;
  toOption: (item: { id: string; name: string }) => string;
}

function Chevron(): React.ReactElement {
  return (
    <svg
      aria-hidden="true"
      width="10"
      height="10"
      viewBox="0 0 10 10"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
    >
      <path d="M2 4l3 3 3-3" />
    </svg>
  );
}

function ScopeSwitcher(props: ScopeSwitcherProps): React.ReactElement {
  const { currentName, currentId, switchLabel, emptyLabel, allLabel, allTo, queryKey, load, toOption } = props;
  const [open, setOpen] = useState(false);
  const navigate = useNavigate();

  // The list is only needed once the menu is opened.
  const { data, isPending } = useQuery({ queryKey, queryFn: load, enabled: open });
  const options: SwitcherOption[] = (data ?? []).map((item) => ({ ...item, to: toOption(item) }));

  return (
    <DropdownMenu open={open} onOpenChange={setOpen}>
      <DropdownMenuTrigger
        aria-label={`${switchLabel}: ${currentName}`}
        className="inline-flex max-w-48 items-center gap-1.5 rounded-md px-2 py-1 text-sm font-medium hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        <span className="truncate">{currentName}</span>
        <Chevron />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="max-h-80 overflow-y-auto">
        {open && !isPending && options.length === 0 && (
          <div className="px-2 py-1.5 text-sm text-muted-foreground">{emptyLabel}</div>
        )}
        {options.map((option) => (
          <DropdownMenuItem
            key={option.id}
            aria-current={option.id === currentId ? "true" : undefined}
            className={option.id === currentId ? "font-semibold" : undefined}
            onSelect={() => navigate(option.to)}
          >
            {option.name}
          </DropdownMenuItem>
        ))}
        <DropdownMenuSeparator />
        <DropdownMenuItem onSelect={() => navigate(allTo)}>{allLabel}</DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function Separator(): React.ReactElement {
  return (
    <li aria-hidden="true" className="text-muted-foreground">
      /
    </li>
  );
}

/**
 * Organization → Project → Environment, each a switcher (ADR-0124). The
 * segments shown follow how far into the scope tree the URL is; switching is
 * plain navigation, so the URL stays the source of truth.
 */
export function ScopeBreadcrumb(): React.ReactElement | null {
  const { t } = useTranslation();
  const apiClients = useApiClients();
  const { pathname } = useLocation();
  const { org, project, env } = useParams();

  const organizationId = parseScopedParam(org);
  const projectId = parseScopedParam(project);
  const environmentId = parseScopedParam(env);
  if (!org || !organizationId) return null;

  const paths = buildScopePaths({ org, project, env });
  const withOrg = (id: string, name: string) => `/o/${formatScopedParam(name, id)}`;

  return (
    <nav aria-label={t("shell.breadcrumb")}>
      <ol className="flex items-center gap-1">
        <li>
          <ScopeSwitcher
            currentName={nameFromScopedParam(org) || t("shell.organization")}
            currentId={organizationId}
            switchLabel={t("shell.switchOrganization")}
            emptyLabel={t("shell.noOrganizations")}
            allLabel={t("shell.allOrganizations")}
            allTo="/o"
            queryKey={["switcher", "organizations"]}
            load={async () =>
              (await apiClients.organizationAdmin.listOrganizations({})).organizations.map(
                ({ organizationId, name }) => ({ id: organizationId, name }),
              )
            }
            toOption={(item) => withOrg(item.id, item.name)}
          />
        </li>
        {project && projectId && (
          <>
            <Separator />
            <li>
              <ScopeSwitcher
                currentName={nameFromScopedParam(project) || t("shell.project")}
                currentId={projectId}
                switchLabel={t("shell.switchProject")}
                emptyLabel={t("shell.noProjects")}
                allLabel={t("shell.allProjects")}
                allTo={paths.organization()}
                queryKey={["switcher", "projects", organizationId]}
                load={async () =>
                  (await apiClients.projectAdmin.listProjects({ organizationId })).projects.map(
                    ({ projectId, name }) => ({ id: projectId, name }),
                  )
                }
                toOption={(item) => `${paths.organization()}/p/${formatScopedParam(item.name, item.id)}`}
              />
            </li>
          </>
        )}
        {project && projectId && !env && (
          <>
            <Separator />
            <li>
              <Link
                to={paths.project("environments")}
                className="rounded px-1 text-muted-foreground hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              >
                {t("shell.allEnvironments")}
              </Link>
            </li>
          </>
        )}
        {project && projectId && env && environmentId && (
          <>
            <Separator />
            <li>
              <ScopeSwitcher
                currentName={nameFromScopedParam(env) || t("shell.environment")}
                currentId={environmentId}
                switchLabel={t("shell.switchEnvironment")}
                emptyLabel={t("shell.noEnvironments")}
                allLabel={t("shell.allEnvironments")}
                allTo={paths.project("environments")}
                queryKey={["switcher", "environments", projectId]}
                load={async () =>
                  (await apiClients.projectAdmin.listEnvironments({ projectId })).environments.map(
                    ({ environmentId, name }) => ({ id: environmentId, name }),
                  )
                }
                toOption={(item) => switchEnvironmentPath(pathname, formatScopedParam(item.name, item.id))}
              />
            </li>
          </>
        )}
      </ol>
    </nav>
  );
}
