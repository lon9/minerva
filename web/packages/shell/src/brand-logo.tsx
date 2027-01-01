import { cn } from "@minerva/ui";
import React from "react";

export type BrandLogoVariant = "tenant" | "operator";

interface BrandLogoProps {
  /** Tenant Console uses the primary tile; Operator Console a neutral one so the two are told apart at a glance. */
  variant?: BrandLogoVariant;
  className?: string;
}

/**
 * The minerva owl-eyes mark (same geometry as the favicon). Decorative: the product name is always
 * rendered next to it, so it is hidden from assistive tech. Colors come from theme tokens, so it
 * follows light/dark without a second asset.
 */
export function BrandLogo({ variant = "tenant", className }: BrandLogoProps): React.ReactElement {
  const isOperator = variant === "operator";
  const tile = isOperator ? "fill-foreground" : "fill-primary";
  const eye = isOperator ? "fill-background" : "fill-primary-foreground";
  return (
    <svg aria-hidden="true" focusable="false" viewBox="0 0 32 32" className={cn("size-7 shrink-0", className)}>
      <rect width="32" height="32" rx="7" className={tile} />
      <path d="M6 6l6 4H6zM26 6l-6 4h6z" className={eye} />
      <circle cx="11" cy="17" r="5.5" className={eye} />
      <circle cx="21" cy="17" r="5.5" className={eye} />
      <circle cx="11" cy="17.5" r="2.4" className="fill-primary" />
      <circle cx="21" cy="17.5" r="2.4" className="fill-primary" />
    </svg>
  );
}
