import { cn } from "../utils/cn";

export interface TimeCellProps {
  /** The instant, used for the `dateTime` attribute. */
  value: Date | string;
  /** Visible text, e.g. "3 minutes ago". The caller formats it for the locale. */
  relative: string;
  /** Absolute time in the viewer's time zone, shown on hover (DES-23 decision 4). */
  absolute: string;
  className?: string;
}

function TimeCell({ value, relative, absolute, className }: TimeCellProps) {
  const iso = value instanceof Date ? value.toISOString() : value;
  return (
    <time dateTime={iso} title={absolute} className={cn("whitespace-nowrap text-muted-foreground", className)}>
      {relative}
    </time>
  );
}

export { TimeCell };
