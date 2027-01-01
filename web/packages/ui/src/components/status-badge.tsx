import { cva } from "class-variance-authority";
import * as React from "react";
import { cn } from "../utils/cn";

export type StatusTone = "success" | "info" | "warning" | "destructive" | "neutral" | "muted";

const statusBadgeVariants = cva(
  "inline-flex w-fit items-center gap-1.5 whitespace-nowrap rounded-full px-2.5 py-0.5 text-xs font-medium",
  {
    variants: {
      tone: {
        success: "bg-success-muted text-success",
        info: "bg-info-muted text-info",
        warning: "bg-warning-muted text-warning",
        destructive: "bg-destructive-muted text-destructive",
        neutral: "bg-muted text-muted-foreground",
        // Going away (deleting/deleted): outlined, so it reads as fading rather than as a stopped resource.
        muted: "border border-border bg-transparent text-muted-foreground",
      },
    },
    defaultVariants: { tone: "neutral" },
  },
);

const TONE_BY_STATUS: Record<string, StatusTone> = {
  ready: "success",
  running: "success",
  succeeded: "success",
  active: "success",
  healthy: "success",
  approved: "success",
  building: "info",
  deploying: "info",
  progressing: "info",
  creating: "info",
  pending: "info",
  degraded: "warning",
  waiting: "info",
  failed: "destructive",
  error: "destructive",
  rejected: "destructive",
  unhealthy: "destructive",
  deleting: "muted",
  deleted: "muted",
};

export function toneForStatus(status: string): StatusTone {
  return TONE_BY_STATUS[status.trim().toLowerCase()] ?? "neutral";
}

export interface StatusBadgeProps extends React.HTMLAttributes<HTMLSpanElement> {
  tone?: StatusTone;
  /** Raw status string; derives the tone and is the label when no children are given. */
  status?: string;
}

// The dot is decorative; the text label carries the meaning so color is never the only cue.
function StatusBadge({ tone, status, children, className, ...props }: StatusBadgeProps) {
  const resolved = tone ?? (status ? toneForStatus(status) : "neutral");
  return (
    <span data-tone={resolved} className={cn(statusBadgeVariants({ tone: resolved }), className)} {...props}>
      <span aria-hidden="true" className="size-1.5 rounded-full bg-current" />
      {children ?? status}
    </span>
  );
}

export { StatusBadge, statusBadgeVariants };
