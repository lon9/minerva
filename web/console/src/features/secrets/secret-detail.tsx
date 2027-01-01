import { Code, ConnectError } from "@connectrpc/connect";
import { type ApiClients, getErrorMessage, type Secret } from "@minerva/api-client";
import { currentLocale, formatDateTime, useTranslation } from "@minerva/i18n";
import { NotFoundPage } from "@minerva/shell";
import { Button, ConfirmDialog, PageHeader, Skeleton, useToast } from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { Link, useParams } from "react-router-dom";
import { ForbiddenPage, LoadFailedPage } from "../../app/scope/error-pages";
import { useCurrentProject } from "../../lib/current-project-context";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { parseScopedParam } from "../../lib/routing/scoped-id";
import { SECRETS_KEY } from "./model";
import { SecretVersions } from "./secret-versions";

function errorCode(error: unknown): Code | undefined {
  return error instanceof ConnectError ? error.code : undefined;
}

/** One secret, resolved from the `<name>-<id>` URL segment (ADR-0124), with its versions. */
export function SecretDetail({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { secret: param } = useParams();
  const { projectId } = useCurrentProject();
  const paths = useScopePaths();
  const secretId = parseScopedParam(param);
  const [confirmingDelete, setConfirmingDelete] = useState(false);
  const target = { projectId, secretId: secretId ?? "" };

  const secretQuery = useQuery({
    queryKey: [SECRETS_KEY, projectId, "one", secretId],
    queryFn: async () => await apiClients.secretAdmin.getSecret(target),
    enabled: secretId !== null,
  });

  const lifecycle = useMutation({
    mutationFn: async (action: "delete" | "restore") =>
      action === "delete"
        ? await apiClients.secretAdmin.deleteSecret(target)
        : await apiClients.secretAdmin.restoreSecret(target),
    onSuccess: (_, action) => {
      toast({ title: t(action === "delete" ? "secrets.deleted" : "secrets.restored") });
      void queryClient.invalidateQueries({ queryKey: [SECRETS_KEY] });
    },
    onError: (error, action) =>
      toast({
        title: getErrorMessage(error, t(action === "delete" ? "secrets.deleteFailed" : "secrets.restoreFailed")),
        variant: "destructive",
      }),
  });

  if (secretId === null) return <NotFoundPage />;
  if (secretQuery.isError) {
    const code = errorCode(secretQuery.error);
    if (code === Code.NotFound) return <NotFoundPage />;
    if (code === Code.PermissionDenied) return <ForbiddenPage />;
    return <LoadFailedPage onRetry={() => void secretQuery.refetch()} />;
  }
  const secret: Secret | undefined = secretQuery.data;
  if (!secret) return <Skeleton className="m-8 h-8 w-64" />;

  const purgeAt = secret.purgeTime ? formatDateTime(Number(secret.purgeTime.seconds) * 1000, currentLocale()) : "";

  return (
    <div className="p-8">
      <PageHeader
        breadcrumbs={
          <Link to={paths.project("secrets")} className="text-sm text-muted-foreground hover:text-foreground">
            ← {t("secrets.title")}
          </Link>
        }
        title={secret.name}
        description={secret.description || undefined}
        actions={
          secret.deleteTime ? (
            <Button disabled={lifecycle.isPending} onClick={() => lifecycle.mutate("restore")}>
              {t("secrets.restore")}
            </Button>
          ) : (
            <Button variant="outline" onClick={() => setConfirmingDelete(true)}>
              {t("secrets.deleteAction")}
            </Button>
          )
        }
      />
      {secret.deleteTime ? (
        <p className="text-sm text-warning">{t("secrets.deletedNotice", { time: purgeAt })}</p>
      ) : (
        <SecretVersions apiClients={apiClients} secret={secret} />
      )}
      <ConfirmDialog
        open={confirmingDelete}
        onOpenChange={setConfirmingDelete}
        title={t("secrets.deleteTitle")}
        description={t("secrets.deleteDescription", { name: secret.name })}
        confirmLabel={t("common.delete")}
        cancelLabel={t("common.cancel")}
        pending={lifecycle.isPending}
        onConfirm={() => lifecycle.mutate("delete", { onSettled: () => setConfirmingDelete(false) })}
      />
    </div>
  );
}
