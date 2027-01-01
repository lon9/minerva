import { Check, Copy } from "lucide-react";
import * as React from "react";
import { cn } from "../utils/cn";

const COPIED_RESET_MS = 2000;

export interface CopyButtonProps {
  value: string;
  copyLabel?: string;
  copiedLabel?: string;
  className?: string;
}

function CopyButton({ value, copyLabel = "Copy", copiedLabel = "Copied", className }: CopyButtonProps) {
  const [copied, setCopied] = React.useState(false);
  const timer = React.useRef<ReturnType<typeof setTimeout>>(undefined);

  React.useEffect(() => () => clearTimeout(timer.current), []);

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value);
    } catch {
      // Clipboard can be denied (insecure context, permissions); leave the label unchanged.
      return;
    }
    setCopied(true);
    clearTimeout(timer.current);
    timer.current = setTimeout(() => setCopied(false), COPIED_RESET_MS);
  };

  const label = copied ? copiedLabel : copyLabel;
  return (
    <button
      type="button"
      onClick={copy}
      aria-label={label}
      title={label}
      className={cn(
        "inline-flex size-7 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-accent hover:text-accent-foreground",
        className,
      )}
    >
      {copied ? <Check className="size-4" aria-hidden="true" /> : <Copy className="size-4" aria-hidden="true" />}
    </button>
  );
}

export interface CodeBlockProps extends React.HTMLAttributes<HTMLDivElement> {
  code: string;
  copyLabel?: string;
  copiedLabel?: string;
}

function CodeBlock({ code, copyLabel, copiedLabel, className, ...props }: CodeBlockProps) {
  return (
    <div className={cn("relative rounded-md border border-border bg-muted", className)} {...props}>
      <pre className="overflow-x-auto p-3 pr-12 font-mono text-sm">
        <code>{code}</code>
      </pre>
      <CopyButton value={code} copyLabel={copyLabel} copiedLabel={copiedLabel} className="absolute right-2 top-2" />
    </div>
  );
}

export { CodeBlock, CopyButton };
