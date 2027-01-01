import { getErrorMessage, type OperatorApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, Dialog, DialogContent, DialogHeader, DialogTitle, FormField, Input, useToast } from "@minerva/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { INTERNAL_SERVICE_ACCOUNTS_QUERY_KEY, TRUSTED_SYSTEM_SERVICES_QUERY_KEY } from "./query-keys";

export interface RegisterTarget {
  id: string;
  name: string;
}

interface RegisterDialogProps {
  apiClients: OperatorApiClients;
  /** The account being registered; null closes the dialog. */
  target: RegisterTarget | null;
  onClose: () => void;
}

/**
 * RegisterTrustedSystemService (ADR-0025/0026/0098). Service name, operator
 * endpoint and service group are all optional and only sent when filled in,
 * so a bare registration leaves them unset on the server.
 */
export function RegisterDialog({ apiClients, target, onClose }: RegisterDialogProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const [serviceName, setServiceName] = useState("");
  const [operatorEndpoint, setOperatorEndpoint] = useState("");
  const [serviceGroup, setServiceGroup] = useState("");
  const [error, setError] = useState("");
  const [lastTargetId, setLastTargetId] = useState<string | null>(null);

  // Reset the form each time the dialog opens for an account.
  if (target && target.id !== lastTargetId) {
    setLastTargetId(target.id);
    setServiceName("");
    setOperatorEndpoint("");
    setServiceGroup("");
    setError("");
  } else if (!target && lastTargetId !== null) {
    setLastTargetId(null);
  }

  const registerMutation = useMutation({
    mutationFn: async (serviceAccountId: string) =>
      await apiClients.iamPlatformAdmin.registerTrustedSystemService({
        serviceAccountId,
        ...(serviceName ? { serviceName } : {}),
        ...(operatorEndpoint ? { operatorEndpoint } : {}),
        ...(serviceGroup ? { serviceGroup } : {}),
      }),
    onSuccess: () => {
      onClose();
      toast({ title: t("trustedServices.registered") });
      void queryClient.invalidateQueries({ queryKey: INTERNAL_SERVICE_ACCOUNTS_QUERY_KEY });
      void queryClient.invalidateQueries({ queryKey: TRUSTED_SYSTEM_SERVICES_QUERY_KEY });
    },
    onError: (err) => setError(getErrorMessage(err, t("trustedServices.registerFailed"))),
  });

  return (
    <Dialog open={target !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent aria-describedby={undefined}>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (!target) return;
            setError("");
            registerMutation.mutate(target.id);
          }}
          className="grid gap-4"
        >
          <DialogHeader>
            <DialogTitle>{t("trustedServices.registerTitle")}</DialogTitle>
          </DialogHeader>
          <p className="text-sm text-muted-foreground">
            {t("trustedServices.registerDescription", { name: target?.name ?? "" })}
          </p>
          <FormField label={t("trustedServices.serviceNameLabel")}>
            {(controlProps) => (
              <Input
                {...controlProps}
                value={serviceName}
                onChange={(e) => setServiceName(e.target.value)}
                placeholder={t("trustedServices.serviceNamePlaceholder")}
              />
            )}
          </FormField>
          <FormField label={t("trustedServices.operatorEndpointLabel")}>
            {(controlProps) => (
              <Input
                {...controlProps}
                value={operatorEndpoint}
                onChange={(e) => setOperatorEndpoint(e.target.value)}
                placeholder={t("trustedServices.operatorEndpointPlaceholder")}
              />
            )}
          </FormField>
          <FormField label={t("trustedServices.serviceGroupLabel")}>
            {(controlProps) => (
              <Input
                {...controlProps}
                value={serviceGroup}
                onChange={(e) => setServiceGroup(e.target.value)}
                placeholder={t("trustedServices.serviceGroupPlaceholder")}
              />
            )}
          </FormField>
          {error ? (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          ) : null}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="outline" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button type="submit" disabled={registerMutation.isPending}>
              {t("trustedServices.register")}
            </Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}
