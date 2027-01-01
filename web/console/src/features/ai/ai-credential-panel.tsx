import { Code, ConnectError } from "@connectrpc/connect";
import { type AiCredential, AiCredentialScope, type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError } from "@minerva/shell";
import { Button, ConfirmDialog, Dialog, DialogContent, DialogHeader, DialogTitle, useToast } from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { AiCredentialForm } from "./ai-credential-form";
import { useProviderLabel } from "./ai-labels";
import { AI_QUERY_KEY } from "./query-keys";

interface AiCredentialPanelProps {
  apiClients: ApiClients;
  scope: AiCredentialScope;
  scopeId: string;
  /** i18n key of the delete dialog's explanation, which depends on the scope. */
  deleteDescriptionKey: string;
  /** Shown instead of the list when the caller may not manage this scope's credential. */
  deniedMessage?: string;
}

/**
 * The credential of one scope (a Project or an Organization): list, register,
 * edit, enable/disable, verify and delete. The key is never shown again after
 * it is saved; the server only reports that one is set.
 */
export function AiCredentialPanel({
  apiClients,
  scope,
  scopeId,
  deleteDescriptionKey,
  deniedMessage,
}: AiCredentialPanelProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const providerLabel = useProviderLabel();
  const [formOpen, setFormOpen] = useState(false);
  const [editing, setEditing] = useState<AiCredential | undefined>(undefined);
  const [toDelete, setToDelete] = useState<AiCredential | null>(null);

  const listQuery = useQuery({
    queryKey: [AI_QUERY_KEY, "credentials", scope, scopeId],
    queryFn: async () => await apiClients.ai.listAiCredentials({ scope, scopeId }),
    retry: false,
  });
  const credentials: readonly AiCredential[] = listQuery.data?.credentials ?? [];

  const refresh = () => queryClient.invalidateQueries({ queryKey: [AI_QUERY_KEY] });
  const failure = (fallback: string) => (error: unknown) =>
    toast({ title: getErrorMessage(error, fallback), variant: "destructive" });

  const toggleMutation = useMutation({
    mutationFn: async (c: AiCredential) =>
      await apiClients.ai.setAiCredentialEnabled({ aiCredentialId: c.aiCredentialId, enabled: !c.enabled }),
    onSuccess: refresh,
    onError: failure(t("ai.toggleFailed")),
  });
  const verifyMutation = useMutation({
    mutationFn: async (c: AiCredential) => await apiClients.ai.verifyAiCredential({ aiCredentialId: c.aiCredentialId }),
    onSuccess: refresh,
    onError: failure(t("ai.verifyFailed")),
  });
  const deleteMutation = useMutation({
    mutationFn: async (c: AiCredential) => await apiClients.ai.deleteAiCredential({ aiCredentialId: c.aiCredentialId }),
    onSuccess: () => {
      setToDelete(null);
      toast({ title: t("ai.deleted") });
      void refresh();
    },
    onError: (error) => {
      setToDelete(null);
      failure(t("ai.deleteFailed"))(error);
    },
  });

  const openForm = (credential?: AiCredential) => {
    setEditing(credential);
    setFormOpen(true);
  };

  if (listQuery.isError) {
    const denied = ConnectError.from(listQuery.error).code === Code.PermissionDenied;
    if (denied && deniedMessage) {
      return (
        <p className="rounded border p-4 text-sm" role="status">
          {deniedMessage}
        </p>
      );
    }
    return <LoadError title={t("ai.loadFailed")} error={listQuery.error} onRetry={() => listQuery.refetch()} />;
  }

  return (
    <>
      {credentials.length === 0 && <Button onClick={() => openForm()}>{t("ai.register")}</Button>}

      <Dialog open={formOpen} onOpenChange={setFormOpen}>
        <DialogContent aria-describedby={undefined} className="max-h-[90vh] max-w-xl overflow-y-auto">
          <DialogHeader>
            <DialogTitle>{editing ? t("ai.edit") : t("ai.register")}</DialogTitle>
          </DialogHeader>
          <div className="mt-4">
            <AiCredentialForm
              apiClients={apiClients}
              scope={scope}
              scopeId={scopeId}
              existing={editing}
              onDone={() => {
                setFormOpen(false);
                toast({ title: editing ? t("ai.saved") : t("ai.registered") });
              }}
            />
          </div>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={toDelete !== null}
        onOpenChange={(open) => {
          if (!open) setToDelete(null);
        }}
        title={t("ai.deleteTitle")}
        description={t(deleteDescriptionKey)}
        confirmLabel={t("ai.deleteConfirm")}
        cancelLabel={t("common.cancel")}
        // One credential per scope, so the provider names it; its id means nothing to a person.
        confirmText={toDelete ? providerLabel(toDelete.provider) : ""}
        typeToConfirmLabel={t("ai.typeToConfirm", { id: toDelete ? providerLabel(toDelete.provider) : "" })}
        pending={deleteMutation.isPending}
        onConfirm={() => toDelete && deleteMutation.mutate(toDelete)}
      />

      {credentials.map((c) => (
        <section key={c.aiCredentialId} className="rounded border p-4" aria-label={t("ai.credential")}>
          <dl className="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-1 text-sm">
            <dt className="text-muted-foreground">{t("ai.form.provider")}</dt>
            <dd>{providerLabel(c.provider)}</dd>
            {c.baseUrl && (
              <>
                <dt className="text-muted-foreground">{t("ai.form.baseUrl")}</dt>
                <dd className="break-all">{c.baseUrl}</dd>
              </>
            )}
            <dt className="text-muted-foreground">{t("ai.form.fastModel")}</dt>
            <dd>{c.fastModel}</dd>
            <dt className="text-muted-foreground">{t("ai.form.smartModel")}</dt>
            <dd>{c.smartModel}</dd>
            <dt className="text-muted-foreground">{t("ai.state")}</dt>
            <dd>{c.enabled ? t("ai.enabled") : t("ai.disabled")}</dd>
          </dl>
          {c.lastError && (
            <p className="mt-3 text-sm text-destructive" role="status">
              {c.lastError}
            </p>
          )}
          {c.warnings.map((w) => (
            <p key={w} className="mt-2 text-sm text-warning">
              {w}
            </p>
          ))}
          <div className="mt-4 flex gap-2">
            <Button variant="outline" size="sm" onClick={() => openForm(c)}>
              {t("ai.editButton")}
            </Button>
            <Button
              variant="outline"
              size="sm"
              disabled={toggleMutation.isPending}
              onClick={() => toggleMutation.mutate(c)}
            >
              {c.enabled ? t("ai.disable") : t("ai.enable")}
            </Button>
            <Button
              variant="outline"
              size="sm"
              disabled={verifyMutation.isPending}
              onClick={() => verifyMutation.mutate(c)}
            >
              {t("ai.verify")}
            </Button>
            <Button variant="destructive" size="sm" onClick={() => setToDelete(c)}>
              {t("ai.delete")}
            </Button>
          </div>
        </section>
      ))}
    </>
  );
}
