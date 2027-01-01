import type { OperatorApiClients } from "@minerva/api-client";
import { useAuth } from "@minerva/auth";
import { useTranslation } from "@minerva/i18n";
import { flattenNavigation, RouteAnnouncer, RouteFallback, SideNav, useRouteScopedOpen } from "@minerva/shell";
import { CommandPalette, PageTitleSuffixProvider, Sheet, useCommandPaletteShortcut } from "@minerva/ui";
import React, { Suspense, useMemo, useState } from "react";
import { Outlet, useNavigate } from "react-router-dom";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { buildCommandItems } from "./command-items";
import { OPERATOR_NAVIGATION } from "./nav-model";
import { Topbar } from "./topbar";
import { useProjectDeletionResources } from "./use-project-deletion-resources";

/**
 * AppShell is the common layout for every signed-in Operator page: a top bar,
 * the grouped left nav (a drawer on narrow screens) and a shared Suspense
 * boundary. Same parts as the Tenant Console's shell, minus the Org/Project
 * scope - the Operator routes are flat.
 */
export function AppShell(): React.ReactElement {
  const { t } = useTranslation();
  const auth = useAuth();
  const apiClients = useMemo(() => buildOperatorApiClients(auth), [auth]);
  const navigate = useNavigate();
  // A followed link or the browser Back button both end up here: the drawer should not outlive the page it led to.
  const [menuOpen, setMenuOpen] = useRouteScopedOpen();
  const [paletteOpen, setPaletteOpen] = useState(false);
  useCommandPaletteShortcut(setPaletteOpen);

  const nav = <SideNav groups={OPERATOR_NAVIGATION} onNavigate={() => setMenuOpen(false)} />;

  return (
    <PageTitleSuffixProvider suffix={`${t("shell.operatorConsoleName")} · ${t("shell.productName")}`}>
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
          <aside className="hidden w-64 shrink-0 overflow-y-auto border-r border-border md:block">{nav}</aside>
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
        <OperatorCommandPalette
          open={paletteOpen}
          onOpenChange={setPaletteOpen}
          apiClients={apiClients}
          go={navigate}
        />
      </div>
    </PageTitleSuffixProvider>
  );
}

interface OperatorCommandPaletteProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  apiClients: OperatorApiClients;
  go: (to: string) => void;
}

/** The palette loads its resource lists only once it has been opened. */
function OperatorCommandPalette({
  open,
  onOpenChange,
  apiClients,
  go,
}: OperatorCommandPaletteProps): React.ReactElement {
  const { t } = useTranslation();
  const projectDeletions = useProjectDeletionResources({
    apiClients,
    enabled: open,
    label: (name) => `${t("operatorNav.projectDeletions")}: ${name}`,
  });

  const items = buildCommandItems({
    pages: flattenNavigation(OPERATOR_NAVIGATION),
    pageLabel: (page) => t(page.labelKey),
    resources: projectDeletions,
    labels: { pages: t("shell.pages"), resources: t("shell.resources") },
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
