import { useTranslation } from "@minerva/i18n";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@minerva/ui";
import React from "react";
import { useNavigate } from "react-router-dom";

const SOURCE_CODE_URL = "https://github.com/lon9/minerva";

function UserIcon(): React.ReactElement {
  return (
    <svg
      aria-hidden="true"
      width="16"
      height="16"
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
    >
      <circle cx="8" cy="5.5" r="2.5" />
      <path d="M3 13.5c.7-2.4 2.6-3.5 5-3.5s4.3 1.1 5 3.5" />
    </svg>
  );
}

export interface UserMenuProps {
  /** Shown at the top of the menu once known; the menu works without it. */
  email?: string;
  /** Pages of the signed-in user in this app, listed first. */
  links?: readonly { label: string; to: string }[];
}

export function UserMenu({ email, links = [] }: UserMenuProps): React.ReactElement {
  const { t } = useTranslation();
  const navigate = useNavigate();

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        aria-label={t("shell.userMenu")}
        className="inline-flex h-9 w-9 items-center justify-center rounded-md hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        <UserIcon />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        {email && <DropdownMenuLabel>{email}</DropdownMenuLabel>}
        {email && <DropdownMenuSeparator />}
        {links.map((link) => (
          <DropdownMenuItem key={link.to} onSelect={() => navigate(link.to)}>
            {link.label}
          </DropdownMenuItem>
        ))}
        <DropdownMenuItem onSelect={() => navigate("/docs")}>{t("common.docs")}</DropdownMenuItem>
        {/* AGPL-3.0 section 13: offer the running version's source to remote users. */}
        <DropdownMenuItem asChild>
          <a href={SOURCE_CODE_URL} target="_blank" rel="noopener noreferrer">
            {t("common.sourceCode")}
          </a>
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        {/* Client-side navigate, not a full page load: a reload here would wipe the
            in-memory token store (ADR-0015) before LogoutPage can read the id token
            Hydra's RP-Initiated Logout needs (id_token_hint). */}
        <DropdownMenuItem onSelect={() => navigate("/logout")}>{t("common.logout")}</DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
