import { MoreHorizontal } from "lucide-react";
import * as React from "react";
import { cn } from "../utils/cn";
import { DropdownMenu, DropdownMenuContent, DropdownMenuTrigger } from "./dropdown-menu";

export interface RowActionsProps {
  /** Accessible name of the trigger, e.g. "Actions for web". Required: the trigger is icon-only. */
  label: string;
  /** `DropdownMenuItem`s. The primary action of a row is the name link, not an item here. */
  children: React.ReactNode;
  className?: string;
}

// Row-end "⋯" menu (DES-23 decision 2): destructive and secondary actions live
// here so they never compete with the name link for attention.
function RowActions({ label, children, className }: RowActionsProps) {
  return (
    // Non-modal: a modal menu leaves `pointer-events: none` on <body> when an item opens a Dialog.
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger
        aria-label={label}
        className={cn(
          "inline-flex size-8 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-accent-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
          className,
        )}
      >
        <MoreHorizontal className="size-4" aria-hidden="true" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">{children}</DropdownMenuContent>
    </DropdownMenu>
  );
}

export { RowActions };
