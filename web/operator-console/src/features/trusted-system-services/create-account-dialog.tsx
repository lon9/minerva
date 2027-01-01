import { getErrorMessage, type OperatorApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import type { OneTimeSecret } from "@minerva/shell";
import { Button, Dialog, DialogContent, DialogHeader, DialogTitle, FormField, Input, useToast } from "@minerva/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { INTERNAL_SERVICE_ACCOUNTS_QUERY_KEY } from "./query-keys";

interface CreateAccountDialogProps {
  apiClients: OperatorApiClients;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Called with the credentials the server returns exactly once, at creation. */
  onCreated: (secret: OneTimeSecret) => void;
}

/**
 * CreateInternalServiceAccount (ADR-0026): creates (or finds) a ServiceAccount
 * under the internal Project for any internal system service. The client_secret
 * is only ever returned once, at creation, so an already-existing account yields
 * a toast instead of credentials.
 */
export function CreateAccountDialog({
  apiClients,
  open,
  onOpenChange,
  onCreated,
}: CreateAccountDialogProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const [name, setName] = useState("");
  const [error, setError] = useState("");

  const createMutation = useMutation({
    mutationFn: async () => await apiClients.iamPlatformAdmin.createInternalServiceAccount({ name }),
    onSuccess: (result) => {
      onOpenChange(false);
      void queryClient.invalidateQueries({ queryKey: INTERNAL_SERVICE_ACCOUNTS_QUERY_KEY });
      if (result.alreadyExisted) {
        toast({ title: t("trustedServices.alreadyExisted") });
        return;
      }
      onCreated({ clientId: result.hydraClientId, clientSecret: result.clientSecret });
    },
    onError: (err) => setError(getErrorMessage(err, t("trustedServices.createFailed"))),
  });

  const handleOpenChange = (next: boolean): void => {
    if (next) {
      setName("");
      setError("");
    }
    onOpenChange(next);
  };

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent aria-describedby={undefined}>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            setError("");
            createMutation.mutate();
          }}
          className="grid gap-4"
        >
          <DialogHeader>
            <DialogTitle>{t("trustedServices.createTitle")}</DialogTitle>
          </DialogHeader>
          <p className="text-sm text-muted-foreground">{t("trustedServices.createDescription")}</p>
          <FormField label={t("trustedServices.nameLabel")}>
            {(controlProps) => (
              <Input
                {...controlProps}
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder={t("trustedServices.namePlaceholder")}
              />
            )}
          </FormField>
          {error ? (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          ) : null}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="outline" onClick={() => handleOpenChange(false)}>
              {t("common.cancel")}
            </Button>
            <Button type="submit" disabled={!name || createMutation.isPending}>
              {t("common.create")}
            </Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}
