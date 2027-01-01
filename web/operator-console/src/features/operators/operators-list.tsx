import { getErrorMessage, type OperatorApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useQueryParam, useTableLabels } from "@minerva/shell";
import {
  Button,
  ConfirmDialog,
  DataTable,
  type DataTableColumn,
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  EmptyState,
  FormField,
  PageHeader,
  Select,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";

const OPERATORS_QUERY_KEY = ["platform-operators"];

interface OperatorRow {
  userId: string;
  email: string;
}

/**
 * Operator management (ADR-0023 10.6/10.7章): GrantOperator/RevokeOperator/
 * ListOperators. RevokeOperator refuses to leave zero registered Operators
 * (admin.ErrLastPlatformOperator -> CodeFailedPrecondition) - surfaced here
 * as the server's message rather than predicted client-side, since the
 * server already enforces it authoritatively.
 */
export function OperatorsList({ apiClients }: { apiClients: OperatorApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const [query, setQuery] = useQueryParam("q");
  const [grantOpen, setGrantOpen] = useState(false);
  const [grantUserId, setGrantUserId] = useState("");
  const [grantError, setGrantError] = useState("");
  const [toRevoke, setToRevoke] = useState<OperatorRow | null>(null);
  const tableLabels = useTableLabels(t("operators.filter"));

  const operatorsQuery = useQuery({
    queryKey: OPERATORS_QUERY_KEY,
    queryFn: () => apiClients.iamPlatformAdmin.listOperators({}),
  });
  const usersQuery = useQuery({
    queryKey: ["users"],
    queryFn: () => apiClients.iamPlatformAdmin.listAllUsers({}),
  });

  const users = usersQuery.data?.users ?? [];
  const emailByUserId = new Map(users.map((user) => [user.userId, user.email]));
  const rows: readonly OperatorRow[] = (operatorsQuery.data?.userIds ?? []).map((userId) => ({
    userId,
    email: emailByUserId.get(userId) ?? "",
  }));

  const refresh = (): void => {
    void queryClient.invalidateQueries({ queryKey: OPERATORS_QUERY_KEY });
  };

  const grantMutation = useMutation({
    mutationFn: async () => await apiClients.iamPlatformAdmin.grantOperator({ userId: grantUserId }),
    onSuccess: () => {
      setGrantOpen(false);
      toast({ title: t("operators.granted") });
      refresh();
    },
    onError: (error) => setGrantError(getErrorMessage(error, t("operators.grantFailed"))),
  });

  const revokeMutation = useMutation({
    mutationFn: async (userId: string) => await apiClients.iamPlatformAdmin.revokeOperator({ userId }),
    onSuccess: () => {
      toast({ title: t("operators.revoked") });
      refresh();
    },
    onError: (error) => toast({ title: getErrorMessage(error, t("operators.revokeFailed")), variant: "destructive" }),
    onSettled: () => setToRevoke(null),
  });

  const handleGrantOpenChange = (open: boolean): void => {
    setGrantOpen(open);
    if (open) {
      setGrantUserId("");
      setGrantError("");
    }
  };

  const displayName = (row: OperatorRow): string => row.email || row.userId;

  const columns: readonly DataTableColumn<OperatorRow>[] = [
    { id: "email", header: t("operators.email"), sortValue: (row) => row.email, cell: (row) => row.email || "—" },
    {
      id: "userId",
      header: t("operators.userId"),
      sortValue: (row) => row.userId,
      cell: (row) => <span className="font-mono text-xs">{row.userId}</span>,
    },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) => (
        <Button
          variant="destructive"
          size="sm"
          aria-label={t("operators.revokeLabel", { user: displayName(row) })}
          disabled={revokeMutation.isPending}
          onClick={() => setToRevoke(row)}
        >
          {t("operators.revoke")}
        </Button>
      ),
    },
  ];

  return (
    <div className="p-8">
      <PageHeader
        title={t("operators.title")}
        description={t("operators.description")}
        actions={<Button onClick={() => handleGrantOpenChange(true)}>{t("operators.grant")}</Button>}
      />

      <Dialog open={grantOpen} onOpenChange={handleGrantOpenChange}>
        <DialogContent aria-describedby={undefined}>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              setGrantError("");
              grantMutation.mutate();
            }}
            className="grid gap-4"
          >
            <DialogHeader>
              <DialogTitle>{t("operators.grantTitle")}</DialogTitle>
            </DialogHeader>
            <FormField label={t("operators.userLabel")}>
              {(controlProps) => (
                <Select
                  {...controlProps}
                  options={users.map((user) => ({ value: user.userId, label: `${user.email} (${user.userId})` }))}
                  value={grantUserId}
                  onValueChange={setGrantUserId}
                  placeholder={t("operators.userPlaceholder")}
                />
              )}
            </FormField>
            {grantError ? (
              <p role="alert" className="text-sm text-destructive">
                {grantError}
              </p>
            ) : null}
            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" onClick={() => handleGrantOpenChange(false)}>
                {t("common.cancel")}
              </Button>
              <Button type="submit" disabled={!grantUserId || grantMutation.isPending}>
                {t("operators.grant")}
              </Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={toRevoke !== null}
        onOpenChange={(open) => {
          if (!open) setToRevoke(null);
        }}
        title={t("operators.revokeTitle")}
        description={t("operators.revokeDescription", { user: toRevoke ? displayName(toRevoke) : "" })}
        confirmLabel={t("operators.revokeConfirm")}
        cancelLabel={t("common.cancel")}
        pending={revokeMutation.isPending}
        onConfirm={() => toRevoke && revokeMutation.mutate(toRevoke.userId)}
      />

      {operatorsQuery.isError ? (
        <LoadError
          title={t("operators.loadFailed")}
          error={operatorsQuery.error}
          onRetry={() => operatorsQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={rows}
          getRowId={(row) => row.userId}
          labels={tableLabels}
          filterText={(row) => `${row.email} ${row.userId}`}
          query={query}
          onQueryChange={setQuery}
          loading={operatorsQuery.isPending}
          emptyState={<EmptyState title={t("operators.empty")} description={t("operators.emptyDescription")} />}
        />
      )}
    </div>
  );
}
