import { useTranslation } from "@minerva/i18n";
import { AsyncMarkdown, EmptyState, ThemeSwitcher } from "@minerva/ui";
import React, { useCallback, useMemo, useState } from "react";
import { Link, useParams } from "react-router-dom";
import { LocaleSwitcher } from "./locale-switcher";

export type DocsPortalSurface = "guide" | "api" | "cli" | "cli-operator" | "sdk" | "mcp";

/** The part of a docs-content entry the portal needs; `DocEntry` satisfies it. */
export interface DocsPortalEntry {
  surface: DocsPortalSurface;
  title: string;
  loadBody: () => Promise<string>;
}

/** Human-readable section labels so the sidebar makes clear whether an entry is CLI, SDK, API, etc. */
const SURFACE_LABELS: Record<DocsPortalSurface, string> = {
  guide: "Guides",
  api: "API",
  cli: "CLI (minerva)",
  "cli-operator": "CLI (minerva-operator)",
  sdk: "SDK",
  mcp: "MCP Tools",
};

const SURFACE_ORDER: DocsPortalSurface[] = ["guide", "api", "cli", "cli-operator", "sdk", "mcp"];

/** A section with more entries than this starts collapsed. */
const SECTION_DEFAULT_OPEN_MAX = 15;

/**
 * The sub-group an entry belongs to inside its section: a CLI command's first subcommand
 * ("minerva iam whoami" and "minerva iam" -> "iam") or an MCP tool's service prefix ("project_create_project" -> "project").
 */
function groupKeyOf(entry: DocsPortalEntry): string | undefined {
  if (entry.surface === "cli" || entry.surface === "cli-operator") {
    const words = entry.title.split(" ");
    return words.length > 1 ? words[1] : undefined;
  }
  if (entry.surface === "mcp") {
    const [prefix, ...rest] = entry.title.split("_");
    return rest.length > 0 ? prefix : undefined;
  }
  return undefined;
}

interface NavGroup {
  id: string;
  label: string;
  items: DocsPortalEntry[];
}

type NavNode = { kind: "group"; group: NavGroup } | { kind: "entry"; entry: DocsPortalEntry };

interface NavSection {
  surface: DocsPortalSurface;
  /** Groups and single pages in display order. */
  nodes: NavNode[];
  count: number;
}

const byTitle = (a: DocsPortalEntry, b: DocsPortalEntry): number => a.title.localeCompare(b.title);

/**
 * What a single page sorts under among the other single pages: the word a group would be named after,
 * so "minerva version" sorts as "version" rather than under the shared "minerva" prefix.
 */
function sortKeyOf(entry: DocsPortalEntry): string {
  if (entry.surface === "cli" || entry.surface === "cli-operator") {
    const words = entry.title.split(" ");
    return words.length > 1 ? words[1] : entry.title;
  }
  return entry.title;
}

const nodeKey = (node: NavNode): string => (node.kind === "group" ? node.group.label : sortKeyOf(node.entry));

function buildSection(surface: DocsPortalSurface, items: DocsPortalEntry[]): NavSection {
  // Guides keep their authored order (the first one is the landing page); generated reference pages are alphabetical.
  if (surface === "guide") {
    return {
      surface,
      nodes: items.map((entry) => ({ kind: "entry", entry })),
      count: items.length,
    };
  }
  const byKey = new Map<string, DocsPortalEntry[]>();
  for (const entry of items) {
    const key = groupKeyOf(entry);
    if (key !== undefined) byKey.set(key, [...(byKey.get(key) ?? []), entry]);
  }
  const grouped = new Set<DocsPortalEntry>();
  const nodes: NavNode[] = [];
  for (const [key, members] of byKey) {
    if (members.length < 2) continue;
    for (const m of members) grouped.add(m);
    nodes.push({
      kind: "group",
      group: {
        id: `${surface}/${key}`,
        label: key,
        items: [...members].sort(byTitle),
      },
    });
  }
  for (const entry of items) if (!grouped.has(entry)) nodes.push({ kind: "entry", entry });
  // Single pages first, then the groups; each alphabetical.
  nodes.sort((x, y) => Number(x.kind === "group") - Number(y.kind === "group") || nodeKey(x).localeCompare(nodeKey(y)));
  return { surface, nodes, count: items.length };
}

const docPath = (entry: DocsPortalEntry): string => `/docs/${entry.surface}/${encodeURIComponent(entry.title)}`;

/**
 * The documentation portal (docs-portal-design.md 4.3/5章) over the entries a
 * Console is allowed to show - the Tenant Console passes only tenant-facing
 * docs, the Operator Console adds the operator-only ones. Served outside
 * RequireAuth (ADR-0038 Decision - a public route) at /docs/*. The page is
 * addressed as /docs/<surface>/<title>, so a link opens the same page for
 * anyone; a path naming no entry is "not found", never a fallback.
 */
export function DocsPortal({ entries }: { entries: readonly DocsPortalEntry[] }): React.ReactElement {
  const { t } = useTranslation();
  const { "*": splat = "" } = useParams();

  const [filter, setFilter] = useState("");
  // Explicit open/closed choices by section or group id; anything unset falls back to the default.
  const [toggled, setToggled] = useState<ReadonlyMap<string, boolean>>(new Map());

  const query = filter.trim().toLowerCase();
  const sections = useMemo(() => {
    const bySurface = new Map<DocsPortalSurface, DocsPortalEntry[]>();
    for (const entry of entries) {
      if (query !== "" && !entry.title.toLowerCase().includes(query)) continue;
      bySurface.set(entry.surface, [...(bySurface.get(entry.surface) ?? []), entry]);
    }
    return SURFACE_ORDER.filter((surface) => bySurface.has(surface)).map((surface) =>
      buildSection(surface, bySurface.get(surface)!),
    );
  }, [entries, query]);

  // No path means the first page.
  const [surface, ...titleParts] = splat.split("/").filter(Boolean);
  const current =
    splat === "" ? entries[0] : entries.find((e) => e.surface === surface && e.title === titleParts.join("/"));

  const isOpen = (id: string, containsCurrent: boolean, defaultOpen: boolean): boolean =>
    query !== "" || (toggled.get(id) ?? (containsCurrent || defaultOpen));
  const toggle = (id: string, open: boolean) => setToggled((prev) => new Map(prev).set(id, !open));

  // A shared link opens deep in a long list; bring the current page into view as its link appears.
  const revealCurrentLink = useCallback((link: HTMLAnchorElement | null) => {
    link?.scrollIntoView?.({ block: "nearest" });
  }, []);

  const renderLink = (entry: DocsPortalEntry) => (
    <li key={`${entry.surface}-${entry.title}`}>
      <Link
        ref={entry === current ? revealCurrentLink : undefined}
        to={docPath(entry)}
        aria-current={entry === current ? "page" : undefined}
        className={entry === current ? "font-medium text-primary" : "text-muted-foreground hover:text-foreground"}
      >
        {entry.title}
      </Link>
    </li>
  );

  return (
    <div className="flex h-screen flex-col bg-background">
      <header className="flex h-14 shrink-0 items-center gap-3 border-b border-border px-4">
        <h1 className="text-lg font-bold text-foreground">minerva docs</h1>
        <Link to="/" className="text-sm text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">
          {t("docs.backToConsole")}
        </Link>
        <div className="ml-auto flex items-center gap-2">
          <LocaleSwitcher />
          <ThemeSwitcher
            labels={{
              label: t("theme.label"),
              light: t("theme.light"),
              dark: t("theme.dark"),
              system: t("theme.system"),
            }}
          />
        </div>
      </header>
      <div className="flex min-h-0 flex-1">
        <nav aria-label={t("docs.navLabel")} className="w-64 shrink-0 overflow-y-auto border-r border-border p-4">
          <input
            type="search"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            aria-label={t("docs.filterLabel")}
            placeholder={t("docs.filterPlaceholder")}
            className="mb-4 w-full rounded-md border border-input bg-background px-2 py-1 text-sm"
          />
          {sections.length === 0 && <p className="text-sm text-muted-foreground">{t("docs.noMatches")}</p>}
          {sections.map((section) => {
            const containsCurrent = current?.surface === section.surface;
            const open = isOpen(section.surface, containsCurrent, section.count <= SECTION_DEFAULT_OPEN_MAX);
            return (
              <div key={section.surface} className="mb-4">
                <h2 className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted-foreground">
                  <button
                    type="button"
                    aria-expanded={open}
                    onClick={() => toggle(section.surface, open)}
                    className="flex w-full items-center justify-between uppercase hover:text-foreground"
                  >
                    {SURFACE_LABELS[section.surface]}
                    <span aria-hidden="true" className="font-normal normal-case">
                      {open ? "−" : "+"} {section.count}
                    </span>
                  </button>
                </h2>
                {open && (
                  <ul className="space-y-1 text-sm">
                    {section.nodes.map((node) => {
                      if (node.kind === "entry") return renderLink(node.entry);
                      const { group } = node;
                      const groupOpen = isOpen(group.id, group.items.includes(current as DocsPortalEntry), false);
                      return (
                        <li key={group.id}>
                          <button
                            type="button"
                            aria-expanded={groupOpen}
                            onClick={() => toggle(group.id, groupOpen)}
                            className="flex w-full items-center justify-between text-muted-foreground hover:text-foreground"
                          >
                            <span>{group.label}</span>
                            <span aria-hidden="true" className="text-xs">
                              {groupOpen ? "−" : "+"} {group.items.length}
                            </span>
                          </button>
                          {groupOpen && (
                            <ul className="mt-1 space-y-1 border-l border-border pl-3">
                              {group.items.map(renderLink)}
                            </ul>
                          )}
                        </li>
                      );
                    })}
                  </ul>
                )}
              </div>
            );
          })}
        </nav>
        <main className="relative flex-1 overflow-y-auto p-8">
          {current ? (
            <AsyncMarkdown
              load={current.loadBody}
              errorMessage={t("docs.loadFailed")}
              trusted // the bundled docs are first-party content
            />
          ) : (
            <EmptyState
              title={t(entries.length === 0 ? "docs.empty" : "docs.notFound")}
              description={entries.length === 0 ? undefined : t("docs.notFoundDescription")}
            />
          )}
        </main>
      </div>
    </div>
  );
}
