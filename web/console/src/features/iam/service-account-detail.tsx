import { Code, ConnectError } from "@connectrpc/connect";
import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { NotFoundPage, type OneTimeSecret, OneTimeSecretDialog } from "@minerva/shell";
import { Button, ConfirmDialog, PageHeader, Skeleton, useToast } from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { Link, Navigate, useLocation, useNavigate, useParams } from "react-router-dom";
import { ForbiddenPage, LoadFailedPage } from "../../app/scope/error-pages";
import { useCurrentProject } from "../../lib/current-project-context";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { formatScopedParam, parseScopedParam } from "../../lib/routing/scoped-id";
import { SettingsSection } from "../../lib/settings-section";
import { serviceAccountsQueryKey } from "./service-account-model";
import { WorkloadIdentityBindings } from "./workload-identity-bindings";

function errorCode(error: unknown): Code | undefined {
  return error instanceof ConnectError ? error.code : undefined;
}

/** One ServiceAccount, resolved from the `<name>-<id>` URL segment (ADR-0124). */
export function ServiceAccountDetail({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const location = useLocation();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { serviceAccount: param } = useParams();
  const { projectId } = useCurrentProject();
  const paths = useScopePaths();
  const serviceAccountId = parseScopedParam(param);
  const [rotateOpen, setRotateOpen] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [secret, setSecret] = useState<OneTimeSecret | null>(null);

  const accountQuery = useQuery({
    queryKey: ["service-account", projectId, serviceAccountId],
    queryFn: async () => await apiClients.iamAdmin.getServiceAccount({ serviceAccountId: serviceAccountId as string }),
    enabled: serviceAccountId !== null,
  });

  const rotateMutation = useMutation({
    mutationFn: async () =>
      await apiClients.iamAdmin.rotateServiceAccountKey({ serviceAccountId: serviceAccountId as string }),
    onSuccess: (response) => setSecret({ clientId: response.clientId, clientSecret: response.clientSecret }),
    onError: (error) =>
      toast({ title: getErrorMessage(error, t("serviceAccounts.rotateFailed")), variant: "destructive" }),
    onSettled: () => setRotateOpen(false),
  });

  const deleteMutation = useMutation({
    mutationFn: async () =>
      await apiClients.iamAdmin.deleteServiceAccount({ serviceAccountId: serviceAccountId as string }),
    onSuccess: () => {
      toast({ title: t("serviceAccounts.deleted") });
      void queryClient.invalidateQueries({ queryKey: serviceAccountsQueryKey(projectId) });
      navigate(paths.project("iam/service-accounts"));
    },
    onError: (error) => {
      setDeleteOpen(false);
      toast({ title: getErrorMessage(error, t("serviceAccounts.deleteFailed")), variant: "destructive" });
    },
  });

  if (serviceAccountId === null) return <NotFoundPage />;
  if (accountQuery.isError) {
    const code = errorCode(accountQuery.error);
    if (code === Code.NotFound) return <NotFoundPage />;
    if (code === Code.PermissionDenied) return <ForbiddenPage />;
    return <LoadFailedPage onRetry={() => void accountQuery.refetch()} />;
  }
  const account = accountQuery.data;
  if (!account) return <Skeleton className="m-8 h-8 w-64" />;

  const canonical = formatScopedParam(account.name, account.serviceAccountId);
  if (param !== canonical) {
    const pathname = location.pathname
      .split("/")
      .map((segment) => (segment === param ? canonical : segment))
      .join("/");
    return <Navigate to={{ pathname, search: location.search, hash: location.hash }} replace />;
  }

  return (
    <div className="p-8">
      <PageHeader
        breadcrumbs={
          <Link
            to={paths.project("iam/service-accounts")}
            className="text-sm text-muted-foreground hover:text-foreground"
          >
            ← {t("serviceAccounts.title")}
          </Link>
        }
        title={account.name}
        description={account.serviceAccountId}
      />
      <div className="grid gap-6">
        <SettingsSection
          title={t("serviceAccounts.credentials.title")}
          description={t("serviceAccounts.credentials.description")}
        >
          <Button variant="outline" disabled={rotateMutation.isPending} onClick={() => setRotateOpen(true)}>
            {t("serviceAccounts.rotate")}
          </Button>
        </SettingsSection>
        <SettingsSection
          title={t("serviceAccounts.workload.title")}
          description={t("serviceAccounts.workload.description")}
        >
          <WorkloadIdentityBindings
            apiClients={apiClients}
            projectId={projectId}
            serviceAccountId={account.serviceAccountId}
          />
        </SettingsSection>
        <SettingsSection
          title={t("serviceAccounts.danger.title")}
          description={t("serviceAccounts.danger.description")}
        >
          <Button variant="destructive" onClick={() => setDeleteOpen(true)}>
            {t("serviceAccounts.deleteConfirm")}
          </Button>
        </SettingsSection>
      </div>

      <ConfirmDialog
        open={rotateOpen}
        onOpenChange={setRotateOpen}
        title={t("serviceAccounts.rotateTitle")}
        description={t("serviceAccounts.rotateDescription", { name: account.name })}
        confirmLabel={t("serviceAccounts.rotate")}
        cancelLabel={t("common.cancel")}
        pending={rotateMutation.isPending}
        onConfirm={() => rotateMutation.mutate()}
      />
      <OneTimeSecretDialog secret={secret} onClose={() => setSecret(null)} />
      <ConfirmDialog
        open={deleteOpen}
        onOpenChange={setDeleteOpen}
        title={t("serviceAccounts.deleteTitle")}
        description={t("serviceAccounts.deleteDescription", { name: account.name })}
        confirmLabel={t("serviceAccounts.deleteConfirm")}
        cancelLabel={t("common.cancel")}
        confirmText={account.name}
        typeToConfirmLabel={t("serviceAccounts.typeToConfirm", { name: account.name })}
        pending={deleteMutation.isPending}
        onConfirm={() => deleteMutation.mutate()}
      />
    </div>
  );
}
