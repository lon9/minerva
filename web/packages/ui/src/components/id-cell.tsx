import { cn } from "../utils/cn";
import { CopyButton } from "./code-block";

const DEFAULT_SHORT_LENGTH = 8;

export interface IdCellProps {
  id: string;
  /** Characters shown before the rest is hidden. */
  length?: number;
  copyLabel?: string;
  copiedLabel?: string;
  className?: string;
}

// Shortened identifier with the full value in the tooltip and a copy button.
// Replaces raw 36-character UUIDs in tables (DES-UX-04).
function IdCell({ id, length = DEFAULT_SHORT_LENGTH, copyLabel, copiedLabel, className }: IdCellProps) {
  const short = id.length > length ? id.slice(0, length) : id;
  return (
    <span className={cn("inline-flex items-center gap-1", className)}>
      <code title={id} className="font-mono text-xs text-muted-foreground">
        {short}
      </code>
      <CopyButton value={id} copyLabel={copyLabel} copiedLabel={copiedLabel} className="size-6" />
    </span>
  );
}

export { IdCell };
