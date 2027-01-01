import { type ApiClients, getErrorMessage, type Secret } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, TimestampCell, useQueryParam, useTableLabels } from "@minerva/shell";
import {
  Badge,
  Button,
  DataTable,
  type DataTableColumn,
  EmptyState,
  FormDialog,
  FormField,
  Input,
  PageHeader,
  Switch,
  tableLinkClassName,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { formatScopedParam } from "../../lib/routing/scoped-id";
import { listAllSecrets, SECRETS_KEY } from "./model";

export function SecretList({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { projectId } = useCurrentProject();
  const paths = useScopePaths();
  const [query, setQuery] = useQueryParam("q");
  const [showDeleted, setShowDeleted] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [createError, setCreateError] = useState("");
  const tableLabels = useTableLabels(t("secrets.filter"));

  const secretsQuery = useQuery({
    queryKey: [SECRETS_KEY, projectId, showDeleted],
    queryFn: async () => await listAllSecrets(apiClients, projectId, showDeleted),
  });

  const detailPath = (s: Secret): string => paths.project(`secrets/${formatScopedParam(s.name, s.secretId)}`);

  const createMutation = useMutation({
    mutationFn: async () => await apiClients.secretAdmin.createSecret({ projectId, name, description }),
    onSuccess: (created) => {
      setCreateOpen(false);
      toast({ title: t("secrets.created") });
      void queryClient.invalidateQueries({ queryKey: [SECRETS_KEY] });
      navigate(detailPath(created));
    },
    onError: (error) => setCreateError(getErrorMessage(error, t("secrets.createFailed"))),
  });

  const openCreate = (): void => {
    setName("");
    setDescription("");
    setCreateError("");
    setCreateOpen(true);
  };

  const columns: readonly DataTableColumn<Secret>[] = [
    {
      id: "name",
      header: t("common.name"),
      sortValue: (row) => row.name,
      cell: (row) => (
        <span className="inline-flex items-center gap-2">
          <Link to={detailPath(row)} className={tableLinkClassName}>
            {row.name}
          </Link>
          {row.deleteTime ? <Badge variant="outline">{t("secrets.deletedBadge")}</Badge> : null}
        </span>
      ),
    },
    {
      id: "description",
      header: t("secrets.descriptionLabel"),
      cell: (row) => <span className="text-muted-foreground">{row.description}</span>,
    },
    {
      id: "created",
      header: t("common.created"),
      sortValue: (row) => Number(row.createTime?.seconds ?? 0),
      cell: (row) => <TimestampCell timestamp={row.createTime} />,
    },
  ];

  const createButton = <Button onClick={openCreate}>{t("secrets.create")}</Button>;

  return (
    <div className="p-8">
      <PageHeader title={t("secrets.title")} description={t("secrets.description")} actions={createButton} />
      <div className="mb-4 flex items-center gap-2 text-sm">
        <Switch checked={showDeleted} onCheckedChange={setShowDeleted} aria-label={t("secrets.showDeleted")} />
        <span>{t("secrets.showDeleted")}</span>
      </div>

      <FormDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        title={t("secrets.create")}
        submitLabel={t("common.create")}
        cancelLabel={t("common.cancel")}
        closeLabel={t("common.close")}
        submitDisabled={name === ""}
        pending={createMutation.isPending}
        onSubmit={() => {
          setCreateError("");
          createMutation.mutate();
        }}
      >
        <FormField label={t("common.name")} hint={t("secrets.nameHint")} error={createError}>
          {(props) => (
            <Input {...props} value={name} onChange={(e) => setName(e.target.value)} autoComplete="off" required />
          )}
        </FormField>
        <FormField label={t("secrets.descriptionLabel")} hint={t("secrets.descriptionHint")}>
          {(props) => (
            <Input {...props} value={description} onChange={(e) => setDescription(e.target.value)} autoComplete="off" />
          )}
        </FormField>
      </FormDialog>

      {secretsQuery.isError ? (
        <LoadError title={t("secrets.loadFailed")} error={secretsQuery.error} onRetry={() => secretsQuery.refetch()} />
      ) : (
        <DataTable
          columns={columns}
          data={secretsQuery.data ?? []}
          ariaLabel={t("secrets.title")}
          getRowId={(row) => row.secretId}
          labels={tableLabels}
          filterText={(row) => row.name}
          query={query}
          onQueryChange={setQuery}
          loading={secretsQuery.isPending}
          emptyState={
            <EmptyState title={t("secrets.empty")} description={t("secrets.emptyDescription")} action={createButton} />
          }
        />
      )}
    </div>
  );
}
