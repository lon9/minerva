import { Code, ConnectError } from "@connectrpc/connect";
import { type AiCredential, AiProvider, getErrorMessage, type OperatorApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError } from "@minerva/shell";
import {
  Button,
  ConfirmDialog,
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  EmptyState,
  PageHeader,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { AiCredentialForm } from "./ai-credential-form";
import { AI_OPERATOR_QUERY_KEY } from "./query-keys";

/**
 * The Operator's single LLM credential (ai-service-design.md, OPERATOR scope). It has no id in the
 * URL and at most one row, so "no credential" is a normal state (NotFound), not an error. The API
 * key is write-only: the RPCs return api_key_set only, and a blank key on edit keeps the stored one.
 */
function providerLabelKey(provider: AiProvider): string {
  return provider === AiProvider.ANTHROPIC ? "ai.provider.anthropic" : "ai.provider.openaiCompatible";
}

export function AiCredentialPage({ apiClients }: { apiClients: OperatorApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const [formOpen, setFormOpen] = useState(false);
  const [editing, setEditing] = useState<AiCredential | undefined>(undefined);
  const [confirmingDelete, setConfirmingDelete] = useState(false);

  const credentialQuery = useQuery({
    queryKey: AI_OPERATOR_QUERY_KEY,
    queryFn: async (): Promise<AiCredential | null> => {
      try {
        return await apiClients.aiOperator.getOperatorAiCredential({});
      } catch (err) {
        if (ConnectError.from(err).code === Code.NotFound) return null;
        throw err;
      }
    },
  });
  const credential = credentialQuery.data ?? null;

  const refresh = () => queryClient.invalidateQueries({ queryKey: AI_OPERATOR_QUERY_KEY });
  const failure = (fallback: string) => (error: unknown) =>
    toast({ title: getErrorMessage(error, fallback), variant: "destructive" });

  const toggleMutation = useMutation({
    mutationFn: async (c: AiCredential) =>
      await apiClients.aiOperator.setOperatorAiCredentialEnabled({
        aiCredentialId: c.aiCredentialId,
        enabled: !c.enabled,
      }),
    onSuccess: refresh,
    onError: failure(t("ai.toggleFailed")),
  });
  const verifyMutation = useMutation({
    mutationFn: async (c: AiCredential) =>
      await apiClients.aiOperator.verifyOperatorAiCredential({ aiCredentialId: c.aiCredentialId }),
    onSuccess: refresh,
    onError: failure(t("ai.verifyFailed")),
  });
  const deleteMutation = useMutation({
    mutationFn: async (c: AiCredential) =>
      await apiClients.aiOperator.deleteOperatorAiCredential({ aiCredentialId: c.aiCredentialId }),
    onSuccess: () => {
      toast({ title: t("ai.deleted") });
      void refresh();
    },
    onError: failure(t("ai.deleteFailed")),
    onSettled: () => setConfirmingDelete(false),
  });

  const openForm = (existing?: AiCredential) => {
    setEditing(existing);
    setFormOpen(true);
  };

  return (
    <div className="space-y-6 p-8">
      <PageHeader
        title={t("aiOperator.title")}
        description={t("aiOperator.description")}
        actions={
          credentialQuery.isSuccess && !credential ? (
            <Button onClick={() => openForm()}>{t("ai.register")}</Button>
          ) : undefined
        }
      />

      {credentialQuery.isError ? (
        <LoadError title={t("ai.loadFailed")} error={credentialQuery.error} onRetry={() => credentialQuery.refetch()} />
      ) : credentialQuery.isSuccess && !credential ? (
        <EmptyState title={t("aiOperator.empty")} description={t("aiOperator.emptyDescription")} />
      ) : credential ? (
        <CredentialDetails
          credential={credential}
          busy={toggleMutation.isPending || verifyMutation.isPending}
          onEdit={() => openForm(credential)}
          onToggle={() => toggleMutation.mutate(credential)}
          onVerify={() => verifyMutation.mutate(credential)}
          onDelete={() => setConfirmingDelete(true)}
        />
      ) : null}

      <Dialog open={formOpen} onOpenChange={setFormOpen}>
        <DialogContent aria-describedby={undefined} className="max-h-[90vh] max-w-xl overflow-y-auto">
          <DialogHeader>
            <DialogTitle>{editing ? t("ai.edit") : t("ai.register")}</DialogTitle>
          </DialogHeader>
          <div className="mt-4">
            <AiCredentialForm
              apiClients={apiClients}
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
        open={confirmingDelete}
        onOpenChange={setConfirmingDelete}
        title={t("ai.deleteTitle")}
        description={t("aiOperator.deleteDescription")}
        confirmLabel={t("ai.deleteConfirm")}
        cancelLabel={t("common.cancel")}
        confirmText={credential ? t(providerLabelKey(credential.provider)) : ""}
        typeToConfirmLabel={t("ai.typeToConfirm", { id: credential ? t(providerLabelKey(credential.provider)) : "" })}
        pending={deleteMutation.isPending}
        onConfirm={() => credential && deleteMutation.mutate(credential)}
      />
    </div>
  );
}

interface CredentialDetailsProps {
  credential: AiCredential;
  busy: boolean;
  onEdit: () => void;
  onToggle: () => void;
  onVerify: () => void;
  onDelete: () => void;
}

function CredentialDetails({
  credential: c,
  busy,
  onEdit,
  onToggle,
  onVerify,
  onDelete,
}: CredentialDetailsProps): React.ReactElement {
  const { t } = useTranslation();
  return (
    <section className="rounded border p-4" aria-label={t("ai.credential")}>
      <dl className="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-1 text-sm">
        <dt className="text-muted-foreground">{t("ai.form.provider")}</dt>
        <dd>{t(providerLabelKey(c.provider))}</dd>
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
        <Button variant="outline" size="sm" onClick={onEdit}>
          {t("ai.editButton")}
        </Button>
        <Button variant="outline" size="sm" disabled={busy} onClick={onToggle}>
          {c.enabled ? t("ai.disable") : t("ai.enable")}
        </Button>
        <Button variant="outline" size="sm" disabled={busy} onClick={onVerify}>
          {t("ai.verify")}
        </Button>
        <Button variant="destructive" size="sm" onClick={onDelete}>
          {t("ai.delete")}
        </Button>
      </div>
    </section>
  );
}
