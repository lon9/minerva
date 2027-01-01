import type { OperatorApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { BrandLogo, LocaleSwitcher, UserMenu } from "@minerva/shell";
import { Button, ThemeSwitcher } from "@minerva/ui";
import React from "react";
import { Link } from "react-router-dom";
import { NotificationBell } from "../../features/notifications/notification-bell";

interface TopbarProps {
  apiClients: OperatorApiClients;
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
  return (
    <header className="flex min-h-14 shrink-0 items-center gap-x-2 border-b border-border bg-background px-3">
      <Button variant="ghost" size="icon" className="md:hidden" aria-label={t("shell.openMenu")} onClick={onOpenMenu}>
        <MenuIcon />
      </Button>
      <Link
        to="/"
        className="flex items-center gap-2 rounded focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        <BrandLogo variant="operator" />
        <span className="flex items-baseline gap-2">
          <span className="text-lg font-bold text-foreground">{t("shell.productName")}</span>
          <span className="hidden text-sm text-muted-foreground sm:inline">{t("shell.operatorConsoleName")}</span>
        </span>
      </Link>
      <div className="ml-auto flex items-center gap-x-2">
        <Button variant="outline" size="sm" onClick={onOpenPalette}>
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
        <UserMenu />
      </div>
    </header>
  );
}
