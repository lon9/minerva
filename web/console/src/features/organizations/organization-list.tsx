import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useQueryParam, useTableLabels } from "@minerva/shell";
import {
  Button,
  DataTable,
  type DataTableColumn,
  EmptyState,
  FormDialog,
  FormField,
  Input,
  PageHeader,
  TableLink,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { Link } from "react-router-dom";
import { IdCell } from "../../lib/id-cell";
import { formatScopedParam } from "../../lib/routing/scoped-id";

interface OrganizationListProps {
  apiClients: ApiClients;
}

interface OrganizationRow {
  organizationId: string;
  name: string;
}

export function OrganizationList({ apiClients }: OrganizationListProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const [query, setQuery] = useQueryParam("q");
  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState("");
  const [createError, setCreateError] = useState("");
  const tableLabels = useTableLabels(t("organizations.filter"));

  const organizationsQuery = useQuery({
    queryKey: ["organizations"],
    queryFn: async () => await apiClients.organizationAdmin.listOrganizations({}),
  });
  const organizations: readonly OrganizationRow[] = organizationsQuery.data?.organizations ?? [];

  // UI-side error handling only surfaces the server's decision; the
  // membership check in services/organization is the sole authorization
  // check (ADR-0058: self-contained membership, no IAM CheckPermission).
  const createMutation = useMutation({
    mutationFn: async () => await apiClients.organizationAdmin.createOrganization({ name }),
    onSuccess: () => {
      setCreateOpen(false);
      toast({ title: t("organizations.created") });
      queryClient.invalidateQueries({ queryKey: ["organizations"] });
    },
    onError: (error) => setCreateError(getErrorMessage(error, t("organizations.createFailed"))),
  });

  const handleOpenChange = (open: boolean): void => {
    setCreateOpen(open);
    if (open) {
      setName("");
      setCreateError("");
    }
  };

  const handleCreate = (): void => {
    setCreateError("");
    createMutation.mutate();
  };

  const columns: readonly DataTableColumn<OrganizationRow>[] = [
    {
      id: "name",
      header: t("common.name"),
      cell: (row) => (
        <TableLink asChild>
          <Link to={`/o/${formatScopedParam(row.name, row.organizationId)}`}>{row.name}</Link>
        </TableLink>
      ),
      sortValue: (row) => row.name,
    },
    { id: "id", header: t("common.id"), cell: (row) => <IdCell id={row.organizationId} /> },
  ];

  return (
    <div className="p-8">
      <PageHeader
        title={t("organizations.title")}
        description={t("organizations.description")}
        actions={<Button onClick={() => handleOpenChange(true)}>{t("organizations.create")}</Button>}
      />

      <FormDialog
        open={createOpen}
        onOpenChange={handleOpenChange}
        title={t("organizations.create")}
        error={createError}
        onSubmit={handleCreate}
        submitLabel={t("common.create")}
        cancelLabel={t("common.cancel")}
        closeLabel={t("common.close")}
        pending={createMutation.isPending}
        submitDisabled={!name}
      >
        <FormField label={t("organizations.nameLabel")}>
          {(controlProps) => (
            <Input
              {...controlProps}
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder={t("organizations.namePlaceholder")}
              autoComplete="off"
            />
          )}
        </FormField>
      </FormDialog>

      {organizationsQuery.isError ? (
        <LoadError
          title={t("organizations.loadFailed")}
          error={organizationsQuery.error}
          onRetry={() => organizationsQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={organizations}
          getRowId={(row) => row.organizationId}
          labels={tableLabels}
          filterText={(row) => row.name}
          query={query}
          onQueryChange={setQuery}
          loading={organizationsQuery.isPending}
          emptyState={
            <EmptyState
              title={t("organizations.empty")}
              description={t("organizations.emptyDescription")}
              action={<Button onClick={() => handleOpenChange(true)}>{t("organizations.create")}</Button>}
            />
          }
        />
      )}
    </div>
  );
}
