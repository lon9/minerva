import { useTranslation } from "@minerva/i18n";
import { Button, Dialog, DialogContent, DialogHeader, DialogTitle, FormField, Input } from "@minerva/ui";
import React, { useState } from "react";

interface RenameDialogProps {
  title: string;
  nameLabel: string;
  submitLabel: string;
  currentName: string;
  pending: boolean;
  error: string;
  onSubmit: (name: string) => void;
  onClose: () => void;
}

// Mount it only while a rename is in progress: the input starts from the
// resource's current name each time, and Save stays disabled until the name
// is non-blank and actually different.
export function RenameDialog({
  title,
  nameLabel,
  submitLabel,
  currentName,
  pending,
  error,
  onSubmit,
  onClose,
}: RenameDialogProps): React.ReactElement {
  const { t } = useTranslation();
  const [name, setName] = useState(currentName);
  const trimmed = name.trim();

  const handleSubmit = (e: React.FormEvent): void => {
    e.preventDefault();
    onSubmit(trimmed);
  };

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent aria-describedby={undefined}>
        <form onSubmit={handleSubmit} className="grid gap-4">
          <DialogHeader>
            <DialogTitle>{title}</DialogTitle>
          </DialogHeader>
          <FormField label={nameLabel} error={error}>
            {(controlProps) => (
              <Input {...controlProps} value={name} onChange={(e) => setName(e.target.value)} autoComplete="off" />
            )}
          </FormField>
          <div className="flex justify-end gap-2">
            <Button type="button" variant="outline" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button type="submit" disabled={trimmed === "" || trimmed === currentName || pending}>
              {submitLabel}
            </Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}
