import { getErrorMessage, type OperatorApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, type OneTimeSecret, OneTimeSecretDialog, useQueryParam, useTableLabels } from "@minerva/shell";
import {
  Button,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
  ConfirmDialog,
  DataTable,
  type DataTableColumn,
  EmptyState,
  PageHeader,
  StatusBadge,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { CreateAccountDialog } from "./create-account-dialog";
import { INTERNAL_SERVICE_ACCOUNTS_QUERY_KEY, TRUSTED_SYSTEM_SERVICES_QUERY_KEY } from "./query-keys";
import { RegisterDialog, type RegisterTarget } from "./register-dialog";

// IAM never appears as a row below - it has no ServiceAccount of its own to
// register/revoke trust for, and its catalog is seeded in-process rather
// than fetched over ServiceOperatorService.DescribeCatalog (permissions.go's
// PermissionSpecs doc comment). It still needs a one-time Initialize action
// somewhere, so it gets its own card instead of a manufactured ServiceAccount
// that would imply a network round-trip that never happens.
const IAM_SERVICE_NAME = "iam";

interface AccountRow {
  id: string;
  name: string;
  trusted: boolean;
  serviceName: string;
  operatorEndpoint: string;
  serviceGroup: string;
}

/**
 * Internal ServiceAccounts + trusted system service registry (ADR-0025/0026)
 * + permission catalog initialization (ADR-0029): lists every ServiceAccount
 * under the fixed internal Project (ListInternalServiceAccounts) alongside
 * which ones are registered as trusted (ListTrustedSystemServices), joined
 * client-side by service_account_id since the two RPCs are independent (a
 * ServiceAccount can exist without being trusted yet - that is the point of
 * separating "create the identity" from "grant it trust"). Register/Revoke act
 * on trust; Rotate Secret and Initialize Catalog act per row on whichever
 * ServiceAccount/service_name the row already displays.
 */
export function TrustedSystemServicesList({ apiClients }: { apiClients: OperatorApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const [query, setQuery] = useQueryParam("q");
  const [createOpen, setCreateOpen] = useState(false);
  const [toRegister, setToRegister] = useState<RegisterTarget | null>(null);
  const [toRevoke, setToRevoke] = useState<AccountRow | null>(null);
  const [toRotate, setToRotate] = useState<AccountRow | null>(null);
  const [secret, setSecret] = useState<OneTimeSecret | null>(null);
  const tableLabels = useTableLabels(t("trustedServices.filter"));

  const accountsQuery = useQuery({
    queryKey: INTERNAL_SERVICE_ACCOUNTS_QUERY_KEY,
    queryFn: () => apiClients.iamPlatformAdmin.listInternalServiceAccounts({}),
  });
  const trustedQuery = useQuery({
    queryKey: TRUSTED_SYSTEM_SERVICES_QUERY_KEY,
    queryFn: () => apiClients.iamPlatformAdmin.listTrustedSystemServices({}),
  });

  const trustedByAccountId = new Map(
    (trustedQuery.data?.trustedSystemServices ?? []).map((entry) => [entry.serviceAccountId, entry]),
  );
  const rows: readonly AccountRow[] = (accountsQuery.data?.serviceAccounts ?? []).map((account) => {
    const entry = trustedByAccountId.get(account.serviceAccountId);
    return {
      id: account.serviceAccountId,
      name: account.name,
      trusted: entry !== undefined,
      serviceName: entry?.serviceName ?? "",
      operatorEndpoint: entry?.operatorEndpoint ?? "",
      serviceGroup: entry?.serviceGroup ?? "",
    };
  });

  const revokeMutation = useMutation({
    mutationFn: async (serviceAccountId: string) =>
      await apiClients.iamPlatformAdmin.revokeTrustedSystemService({ serviceAccountId }),
    onSuccess: () => {
      toast({ title: t("trustedServices.revoked") });
      void queryClient.invalidateQueries({ queryKey: INTERNAL_SERVICE_ACCOUNTS_QUERY_KEY });
      void queryClient.invalidateQueries({ queryKey: TRUSTED_SYSTEM_SERVICES_QUERY_KEY });
    },
    onError: (err) => toast({ title: getErrorMessage(err, t("trustedServices.revokeFailed")), variant: "destructive" }),
    onSettled: () => setToRevoke(null),
  });

  const rotateMutation = useMutation({
    mutationFn: async (serviceAccountId: string) =>
      await apiClients.iamPlatformAdmin.rotateServiceAccountSecret({ serviceAccountId }),
    onSuccess: (result) => setSecret({ clientId: result.hydraClientId, clientSecret: result.clientSecret }),
    onError: (err) => toast({ title: getErrorMessage(err, t("trustedServices.rotateFailed")), variant: "destructive" }),
    onSettled: () => setToRotate(null),
  });

  const initializeCatalogMutation = useMutation({
    mutationFn: async (serviceName: string) => {
      if (serviceName === IAM_SERVICE_NAME) {
        return await apiClients.iamPlatformAdmin.seedIAMPermissions({});
      }
      return await apiClients.iamPlatformAdmin.initializeServiceCatalog({ serviceName });
    },
    onSuccess: (_result, serviceName) =>
      toast({ title: t("trustedServices.catalog.initialized", { service: serviceName }) }),
    onError: (err) =>
      toast({ title: getErrorMessage(err, t("trustedServices.catalog.failed")), variant: "destructive" }),
  });

  const columns: readonly DataTableColumn<AccountRow>[] = [
    { id: "name", header: t("trustedServices.name"), sortValue: (row) => row.name, cell: (row) => row.name },
    {
      id: "id",
      header: t("trustedServices.accountId"),
      cell: (row) => <span className="whitespace-nowrap font-mono text-xs">{row.id}</span>,
    },
    {
      id: "trusted",
      header: t("trustedServices.trusted"),
      sortValue: (row) => (row.trusted ? 1 : 0),
      cell: (row) =>
        row.trusted ? (
          <StatusBadge tone="success">{t("trustedServices.statusTrusted")}</StatusBadge>
        ) : (
          <StatusBadge tone="neutral">{t("trustedServices.statusUntrusted")}</StatusBadge>
        ),
    },
    {
      id: "serviceName",
      header: t("trustedServices.serviceName"),
      sortValue: (row) => row.serviceName,
      cell: (row) => row.serviceName || "—",
    },
    {
      id: "operatorEndpoint",
      header: t("trustedServices.operatorEndpoint"),
      cell: (row) => row.operatorEndpoint || "—",
    },
    {
      id: "serviceGroup",
      header: t("trustedServices.serviceGroup"),
      sortValue: (row) => row.serviceGroup,
      cell: (row) => row.serviceGroup || "—",
    },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) => (
        <div className="flex flex-wrap gap-2">
          {row.trusted ? (
            <Button
              variant="destructive"
              size="sm"
              aria-label={t("trustedServices.revokeLabel", { name: row.name })}
              onClick={() => setToRevoke(row)}
            >
              {t("trustedServices.revoke")}
            </Button>
          ) : (
            <Button
              size="sm"
              aria-label={t("trustedServices.registerLabel", { name: row.name })}
              onClick={() => setToRegister({ id: row.id, name: row.name })}
            >
              {t("trustedServices.register")}
            </Button>
          )}
          {row.trusted && row.serviceName ? (
            <Button
              variant="outline"
              size="sm"
              aria-label={t("trustedServices.catalog.initializeLabel", { service: row.serviceName })}
              disabled={initializeCatalogMutation.isPending}
              onClick={() => initializeCatalogMutation.mutate(row.serviceName)}
            >
              {t("trustedServices.catalog.initialize")}
            </Button>
          ) : null}
          <Button
            variant="outline"
            size="sm"
            aria-label={t("trustedServices.rotateLabel", { name: row.name })}
            onClick={() => setToRotate(row)}
          >
            {t("trustedServices.rotate")}
          </Button>
        </div>
      ),
    },
  ];

  return (
    <div className="space-y-6 p-8">
      <PageHeader
        title={t("trustedServices.title")}
        description={t("trustedServices.description")}
        actions={<Button onClick={() => setCreateOpen(true)}>{t("trustedServices.create")}</Button>}
      />

      <Card>
        <CardHeader>
          <CardTitle>{t("trustedServices.catalog.title")}</CardTitle>
          <CardDescription>{t("trustedServices.catalog.description")}</CardDescription>
        </CardHeader>
        <CardContent className="flex items-center gap-4">
          <span className="font-medium">{IAM_SERVICE_NAME}</span>
          <Button
            variant="outline"
            size="sm"
            aria-label={t("trustedServices.catalog.initializeLabel", { service: IAM_SERVICE_NAME })}
            disabled={initializeCatalogMutation.isPending}
            onClick={() => initializeCatalogMutation.mutate(IAM_SERVICE_NAME)}
          >
            {t("trustedServices.catalog.initialize")}
          </Button>
        </CardContent>
      </Card>

      {accountsQuery.isError || trustedQuery.isError ? (
        <LoadError
          title={t("trustedServices.loadFailed")}
          error={accountsQuery.error ?? trustedQuery.error}
          onRetry={() => {
            void accountsQuery.refetch();
            void trustedQuery.refetch();
          }}
        />
      ) : (
        <DataTable
          columns={columns}
          data={rows}
          getRowId={(row) => row.id}
          labels={tableLabels}
          filterText={(row) => `${row.name} ${row.id} ${row.serviceName} ${row.serviceGroup}`}
          query={query}
          onQueryChange={setQuery}
          loading={accountsQuery.isPending || trustedQuery.isPending}
          emptyState={
            <EmptyState title={t("trustedServices.empty")} description={t("trustedServices.emptyDescription")} />
          }
        />
      )}

      <CreateAccountDialog
        apiClients={apiClients}
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={setSecret}
      />
      <RegisterDialog apiClients={apiClients} target={toRegister} onClose={() => setToRegister(null)} />

      <ConfirmDialog
        open={toRevoke !== null}
        onOpenChange={(open) => !open && setToRevoke(null)}
        title={t("trustedServices.revokeTitle")}
        description={t("trustedServices.revokeDescription", { name: toRevoke?.name ?? "" })}
        confirmLabel={t("trustedServices.revokeConfirm")}
        cancelLabel={t("common.cancel")}
        pending={revokeMutation.isPending}
        onConfirm={() => toRevoke && revokeMutation.mutate(toRevoke.id)}
      />
      <ConfirmDialog
        open={toRotate !== null}
        onOpenChange={(open) => !open && setToRotate(null)}
        title={t("trustedServices.rotateTitle")}
        description={t("trustedServices.rotateDescription", { name: toRotate?.name ?? "" })}
        confirmLabel={t("trustedServices.rotateConfirm")}
        cancelLabel={t("common.cancel")}
        pending={rotateMutation.isPending}
        onConfirm={() => toRotate && rotateMutation.mutate(toRotate.id)}
      />
      <OneTimeSecretDialog secret={secret} onClose={() => setSecret(null)} />
    </div>
  );
}
