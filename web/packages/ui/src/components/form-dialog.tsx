import * as React from "react";
import { Button } from "./button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "./dialog";

export interface FormDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: React.ReactNode;
  description?: React.ReactNode;
  /** Form-wide error (e.g. a failed submit). Field errors belong on `FormField`. */
  error?: React.ReactNode;
  onSubmit: () => void;
  submitLabel: string;
  cancelLabel: string;
  closeLabel: string;
  pending?: boolean;
  submitDisabled?: boolean;
  /** Footer button variant; destructive forms use "destructive". */
  submitVariant?: "default" | "destructive";
  children: React.ReactNode;
}

// One shape for every create/edit dialog: title, description, form-wide error
// frame above the footer, Cancel + submit footer, and a close button (DES-UX-11).
function FormDialog({
  open,
  onOpenChange,
  title,
  description,
  error,
  onSubmit,
  submitLabel,
  cancelLabel,
  closeLabel,
  pending = false,
  submitDisabled = false,
  submitVariant = "default",
  children,
}: FormDialogProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent {...(description ? {} : { "aria-describedby": undefined })} closeLabel={closeLabel}>
        <form
          onSubmit={(event) => {
            event.preventDefault();
            onSubmit();
          }}
          className="grid gap-4"
        >
          <DialogHeader>
            <DialogTitle>{title}</DialogTitle>
            {description ? <DialogDescription>{description}</DialogDescription> : null}
          </DialogHeader>
          {children}
          {error ? (
            <p
              role="alert"
              className="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-sm text-destructive"
            >
              {error}
            </p>
          ) : null}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              {cancelLabel}
            </Button>
            <Button type="submit" variant={submitVariant} disabled={submitDisabled || pending}>
              {submitLabel}
            </Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export { FormDialog };
