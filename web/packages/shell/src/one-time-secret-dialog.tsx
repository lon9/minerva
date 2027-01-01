import { useTranslation } from "@minerva/i18n";
import { Button, Dialog, DialogContent, DialogHeader, DialogTitle } from "@minerva/ui";
import React from "react";

export interface OneTimeSecret {
  clientId: string;
  clientSecret: string;
}

/** Shows client credentials that the server returns exactly once; closing discards them. */
export function OneTimeSecretDialog({
  secret,
  onClose,
}: {
  secret: OneTimeSecret | null;
  onClose: () => void;
}): React.ReactElement {
  const { t } = useTranslation();
  return (
    <Dialog open={secret !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("serviceAccounts.secret.title")}</DialogTitle>
        </DialogHeader>
        <p className="text-sm text-muted-foreground">{t("serviceAccounts.secret.warning")}</p>
        {secret ? (
          <dl className="grid gap-2 text-sm">
            <dt className="font-medium">{t("serviceAccounts.secret.clientId")}</dt>
            <dd className="break-all font-mono">{secret.clientId}</dd>
            <dt className="font-medium">{t("serviceAccounts.secret.clientSecret")}</dt>
            <dd className="break-all font-mono">{secret.clientSecret}</dd>
          </dl>
        ) : null}
        <div className="flex justify-end">
          <Button onClick={onClose}>{t("common.close")}</Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
