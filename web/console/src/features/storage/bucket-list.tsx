import { type ApiClients, type Bucket, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, TimestampCell, useFacetParams, useQueryParam, useTableLabels } from "@minerva/shell";
import {
  Button,
  ConfirmDialog,
  DataTable,
  type DataTableColumn,
  type DataTableFacet,
  DropdownMenuItem,
  EmptyState,
  FormDialog,
  FormField,
  Input,
  PageHeader,
  RowActions,
  StatusBadge,
  type StatusTone,
  tableLinkClassName,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { Link } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { useLiveRefetch } from "../../lib/live-refetch";
import { ManagedBy } from "../../lib/managed-by";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { bucketPath } from "./object-path";

interface BucketListProps {
  apiClients: ApiClients;
}

type BucketStatus = "pendingDeletion" | "ready" | "provisioning";

const BUCKET_STATUSES: readonly BucketStatus[] = ["provisioning", "ready", "pendingDeletion"];

const TONE_BY_STATUS: Record<BucketStatus, StatusTone> = {
  pendingDeletion: "muted",
  ready: "success",
  provisioning: "info",
};

// A bucket is Ready once storage-controller has created the SeaweedFS bucket
// (physicalName set); deletion is soft, so a pending-deletion bucket stays
// listed until the grace period ends and can be restored until then.
function statusOf(bucket: Bucket): BucketStatus {
  if (bucket.deleteRequestTime) return "pendingDeletion";
  return bucket.physicalName ? "ready" : "provisioning";
}

// failureReason surfaces the first False condition so a bucket stuck in
// provisioning explains itself without a separate view.
function failureReason(bucket: Bucket): string {
  const failed = bucket.conditions.find((c) => c.status === "False");
  if (!failed) return "";
  return failed.message ? `${failed.reason}: ${failed.message}` : failed.reason;
}

export function BucketList({ apiClients }: BucketListProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { projectId } = useCurrentProject();
  const paths = useScopePaths();
  const [query, setQuery] = useQueryParam("q");
  const [facetValues, setFacetValues] = useFacetParams(["status"]);
  const [createOpen, setCreateOpen] = useState(false);
  const [name, setName] = useState("");
  const [createError, setCreateError] = useState("");
  const [bucketToDelete, setBucketToDelete] = useState<Bucket | null>(null);
  const tableLabels = useTableLabels(t("storage.filter"));

  const bucketsQuery = useQuery({
    queryKey: ["buckets", projectId],
    queryFn: async () => await apiClients.storageAdmin.listBuckets({ projectId }),
    enabled: projectId !== "",
  });
  useLiveRefetch(bucketsQuery, {
    isPending: (listed) => listed.buckets.some((b) => statusOf(b) === "provisioning"),
    notificationKeys: ["bucket_name"],
  });
  const buckets: readonly Bucket[] = bucketsQuery.data?.buckets ?? [];
  // The limit is a hint: a Project that may not read it still gets the list.
  const limitsQuery = useQuery({
    queryKey: ["bucket-limits", projectId],
    queryFn: async () => await apiClients.storageAdmin.getLimits({ projectId }),
    enabled: projectId !== "",
    retry: false,
  });
  const bucketLimit = limitsQuery.data?.limits.find((l) => l.resource === "buckets");

  const refresh = (): void => {
    void queryClient.invalidateQueries({ queryKey: ["buckets", projectId] });
    void queryClient.invalidateQueries({ queryKey: ["bucket-limits", projectId] });
  };

  const createMutation = useMutation({
    mutationFn: async () => await apiClients.storageAdmin.createBucket({ projectId, name: name.trim() }),
    onSuccess: () => {
      setCreateOpen(false);
      toast({ title: t("storage.created") });
      refresh();
    },
    onError: (error) => setCreateError(getErrorMessage(error, t("storage.createFailed"))),
  });

  const deleteMutation = useMutation({
    mutationFn: async (bucketName: string) => await apiClients.storageAdmin.deleteBucket({ projectId, bucketName }),
    onSuccess: () => {
      setBucketToDelete(null);
      toast({ title: t("storage.deleted") });
      refresh();
    },
    onError: (error) => {
      setBucketToDelete(null);
      toast({ title: getErrorMessage(error, t("storage.deleteFailed")), variant: "destructive" });
    },
  });

  const restoreMutation = useMutation({
    mutationFn: async (bucketName: string) => await apiClients.storageAdmin.restoreBucket({ projectId, bucketName }),
    onSuccess: () => {
      toast({ title: t("storage.restored") });
      refresh();
    },
    onError: (error) => toast({ title: getErrorMessage(error, t("storage.restoreFailed")), variant: "destructive" }),
  });

  const isBusy = deleteMutation.isPending || restoreMutation.isPending;

  const handleCreateOpenChange = (open: boolean): void => {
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

  const facets: readonly DataTableFacet<Bucket>[] = [
    {
      id: "status",
      label: t("storage.columns.status"),
      allLabel: t("table.allStatuses"),
      options: BUCKET_STATUSES.map((status) => ({ value: status, label: t(`storage.status.${status}`) })),
      value: statusOf,
    },
  ];

  const columns: readonly DataTableColumn<Bucket>[] = [
    {
      id: "name",
      header: t("common.name"),
      sortValue: (row) => row.name,
      cell: (row) =>
        statusOf(row) === "ready" ? (
          <Link to={paths.project(`storage/${bucketPath(row.name)}`)} className={tableLinkClassName}>
            {row.name}
          </Link>
        ) : (
          row.name
        ),
    },
    {
      id: "status",
      header: t("storage.columns.status"),
      sortValue: (row) => statusOf(row),
      cell: (row) => (
        <StatusBadge tone={TONE_BY_STATUS[statusOf(row)]}>{t(`storage.status.${statusOf(row)}`)}</StatusBadge>
      ),
    },
    {
      id: "versioning",
      header: t("storage.columns.versioning"),
      cell: (row) => (row.versioningEnabled ? t("storage.on") : t("storage.off")),
    },
    { id: "detail", header: t("storage.columns.detail"), cell: (row) => failureReason(row) },
    {
      id: "managedBy",
      header: t("common.managedBy"),
      cell: (row) => <ManagedBy labels={row.labels} />,
    },
    {
      id: "created",
      header: t("common.created"),
      sortValue: (row) => Number(row.createTime?.seconds ?? 0),
      cell: (row) => <TimestampCell timestamp={row.createTime} />,
    },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) =>
        statusOf(row) === "pendingDeletion" ? (
          <Button size="sm" disabled={isBusy} onClick={() => restoreMutation.mutate(row.name)}>
            {t("storage.restore")}
          </Button>
        ) : (
          <RowActions label={t("common.actionsFor", { name: row.name })}>
            <DropdownMenuItem destructive disabled={isBusy} onSelect={() => setBucketToDelete(row)}>
              {t("storage.delete")}
            </DropdownMenuItem>
          </RowActions>
        ),
    },
  ];

  return (
    <div className="p-8">
      <PageHeader
        title={t("storage.title")}
        description={
          <>
            {t("storage.description")}
            {bucketLimit && (
              <span className="block">{t("storage.limit", { used: bucketLimit.used, limit: bucketLimit.limit })}</span>
            )}
          </>
        }
        actions={<Button onClick={() => handleCreateOpenChange(true)}>{t("storage.create")}</Button>}
      />

      <FormDialog
        open={createOpen}
        onOpenChange={handleCreateOpenChange}
        title={t("storage.create")}
        error={createError}
        onSubmit={handleCreate}
        submitLabel={t("common.create")}
        cancelLabel={t("common.cancel")}
        closeLabel={t("common.close")}
        pending={createMutation.isPending}
        submitDisabled={name.trim() === ""}
      >
        <FormField label={t("storage.nameLabel")}>
          {(controlProps) => (
            <Input
              {...controlProps}
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder={t("storage.namePlaceholder")}
              autoComplete="off"
            />
          )}
        </FormField>
      </FormDialog>

      <ConfirmDialog
        open={bucketToDelete !== null}
        onOpenChange={(open) => {
          if (!open) setBucketToDelete(null);
        }}
        title={t("storage.deleteTitle")}
        description={t("storage.deleteDescription", { name: bucketToDelete?.name })}
        confirmLabel={t("storage.deleteConfirm")}
        cancelLabel={t("common.cancel")}
        confirmText={bucketToDelete?.name ?? ""}
        typeToConfirmLabel={t("storage.typeToConfirm", { name: bucketToDelete?.name })}
        pending={deleteMutation.isPending}
        onConfirm={() => bucketToDelete && deleteMutation.mutate(bucketToDelete.name)}
      />

      {bucketsQuery.isError ? (
        <LoadError title={t("storage.loadFailed")} error={bucketsQuery.error} onRetry={() => bucketsQuery.refetch()} />
      ) : (
        <DataTable
          columns={columns}
          data={buckets}
          getRowId={(row) => row.name}
          labels={tableLabels}
          filterText={(row) => row.name}
          query={query}
          onQueryChange={setQuery}
          facets={facets}
          filterValues={facetValues}
          onFilterValuesChange={setFacetValues}
          loading={bucketsQuery.isPending}
          emptyState={
            <EmptyState
              title={t("storage.empty")}
              description={t("storage.emptyDescription")}
              action={<Button onClick={() => handleCreateOpenChange(true)}>{t("storage.create")}</Button>}
            />
          }
        />
      )}
    </div>
  );
}
