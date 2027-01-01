import type { ApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { BrandLogo, LocaleSwitcher, UserMenu } from "@minerva/shell";
import { Button, ThemeSwitcher } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";
import { Link } from "react-router-dom";
import { NotificationBell } from "../../features/notifications/notification-bell";
import { ScopeBreadcrumb } from "./scope-breadcrumb";

interface TopbarProps {
  apiClients: ApiClients;
  onOpenMenu: () => void;
  onOpenPalette: () => void;
}

function MenuIcon(): React.ReactElement {
  return (
    <svg
      aria-hidden="true"
      width="18"
      height="18"
      viewBox="0 0 18 18"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
    >
      <path d="M3 5h12M3 9h12M3 13h12" />
    </svg>
  );
}

export function Topbar({ apiClients, onOpenMenu, onOpenPalette }: TopbarProps): React.ReactElement {
  const { t } = useTranslation();
  const { data: user } = useQuery({
    queryKey: ["current-user"],
    queryFn: async () => await apiClients.iamAdmin.getCurrentUser({}),
  });
  return (
    <header className="flex min-h-14 shrink-0 flex-wrap items-center gap-x-2 border-b border-border bg-background px-3 py-1 lg:flex-nowrap lg:py-0">
      <Button variant="ghost" size="icon" className="md:hidden" aria-label={t("shell.openMenu")} onClick={onOpenMenu}>
        <MenuIcon />
      </Button>
      <Link
        to="/"
        className="mr-2 flex items-center gap-2 rounded text-lg font-bold text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        <BrandLogo />
        {t("shell.productName")}
      </Link>
      {/* Below lg the breadcrumb takes its own row: at md the left nav leaves too little width for one row, and the Environment switcher would be hidden. */}
      <div className="order-last min-w-0 basis-full overflow-x-auto lg:order-0 lg:basis-0 lg:flex-1">
        <ScopeBreadcrumb />
      </div>
      <Button variant="outline" size="sm" className="ml-auto lg:ml-0" onClick={onOpenPalette}>
        <span>{t("shell.commandHint")}</span>
        <kbd className="ml-3 hidden rounded border border-border px-1.5 text-xs text-muted-foreground sm:inline">
          ⌘K
        </kbd>
      </Button>
      <NotificationBell apiClients={apiClients} />
      <div className="hidden sm:block">
        <LocaleSwitcher />
      </div>
      <div className="hidden sm:block">
        <ThemeSwitcher
          labels={{
            label: t("theme.label"),
            light: t("theme.light"),
            dark: t("theme.dark"),
            system: t("theme.system"),
          }}
        />
      </div>
      <UserMenu email={user?.email} links={[{ label: t("mcpClients.title"), to: "/account/mcp-clients" }]} />
    </header>
  );
}
