import * as AlertDialog from "@radix-ui/react-alert-dialog";
import * as React from "react";
import { Button } from "./button";
import { useRestoreFocus } from "./dialog";
import { Input } from "./input";

export interface ConfirmDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: React.ReactNode;
  description?: React.ReactNode;
  /** Block content under the description (e.g. what the deletion takes with it); may contain block elements. */
  details?: React.ReactNode;
  confirmLabel: string;
  cancelLabel: string;
  onConfirm: () => void;
  /** When set, the user must type exactly this text before confirming. */
  confirmText?: string;
  /** Label for the type-to-confirm input; required when confirmText is set. */
  typeToConfirmLabel?: string;
  pending?: boolean;
  pendingLabel?: string;
  /** Defaults to true: confirmations here are destructive. */
  destructive?: boolean;
}

function ConfirmDialog({
  open,
  onOpenChange,
  title,
  description,
  details,
  confirmLabel,
  cancelLabel,
  onConfirm,
  confirmText,
  typeToConfirmLabel,
  pending = false,
  pendingLabel,
  destructive = true,
}: ConfirmDialogProps) {
  const [typed, setTyped] = React.useState("");
  const inputId = React.useId();
  const restoreFocus = useRestoreFocus();

  React.useEffect(() => {
    if (!open) setTyped("");
  }, [open]);

  const nameMatches = confirmText === undefined || typed === confirmText;

  return (
    <AlertDialog.Root open={open} onOpenChange={onOpenChange}>
      <AlertDialog.Portal>
        <AlertDialog.Overlay className="fixed inset-0 z-50 bg-black/50" />
        <AlertDialog.Content
          {...restoreFocus}
          className="fixed left-1/2 top-1/2 z-50 grid w-full max-w-md -translate-x-1/2 -translate-y-1/2 gap-4 rounded-lg border border-border bg-background p-6 shadow-lg"
        >
          <div className="grid gap-2">
            <AlertDialog.Title className="text-lg font-semibold">{title}</AlertDialog.Title>
            <AlertDialog.Description className="text-sm text-muted-foreground">{description}</AlertDialog.Description>
            {details}
          </div>
          {confirmText !== undefined ? (
            <div className="grid gap-1.5">
              <label htmlFor={inputId} className="text-sm font-medium">
                {typeToConfirmLabel}
              </label>
              <Input id={inputId} value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" />
            </div>
          ) : null}
          <div className="flex justify-end gap-2">
            <AlertDialog.Cancel asChild>
              <Button variant="outline" disabled={pending}>
                {cancelLabel}
              </Button>
            </AlertDialog.Cancel>
            <Button
              variant={destructive ? "destructive" : "default"}
              disabled={!nameMatches || pending}
              onClick={onConfirm}
            >
              {pending && pendingLabel ? pendingLabel : confirmLabel}
            </Button>
          </div>
        </AlertDialog.Content>
      </AlertDialog.Portal>
    </AlertDialog.Root>
  );
}

export { ConfirmDialog };
