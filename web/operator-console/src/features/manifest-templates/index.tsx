import { getErrorMessage, type OperatorApiClients } from "@minerva/api-client";
import { useAuth } from "@minerva/auth";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useTableLabels } from "@minerva/shell";
import { Button, ConfirmDialog, DataTable, type DataTableColumn, EmptyState, PageHeader, useToast } from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { type Draft, TemplateForm } from "./template-form";

type Api = OperatorApiClients["manifestPlatform"];
type Row = Awaited<ReturnType<Api["listCommonTemplates"]>>["templates"][number];

const LIST_KEY = ["common-manifest-templates"];

/**
 * The common manifest templates, applicable by every Project (ADR-0179). Only
 * the first page is listed; the server decides who may change them.
 */
export default function ManifestTemplatesFeature(): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const auth = useAuth();
  const api = buildOperatorApiClients(auth).manifestPlatform;
  const queryClient = useQueryClient();
  const tableLabels = useTableLabels(t("operatorManifestTemplates.name"));
  const [viewing, setViewing] = useState<Row | null>(null);
  const [doomed, setDoomed] = useState<Row | null>(null);

  const list = useQuery({
    queryKey: LIST_KEY,
    queryFn: () => api.listCommonTemplates({ pageSize: 100 }),
    refetchOnWindowFocus: false,
  });
  const version = useQuery({
    queryKey: ["common-manifest-template", viewing?.templateId, viewing?.latestVersion],
    queryFn: async () =>
      (await api.getCommonTemplate({ templateId: viewing?.templateId ?? "", version: viewing?.latestVersion ?? 0 }))
        .version ?? null,
    enabled: viewing !== null,
    refetchOnWindowFocus: false,
  });

  const fail = (fallback: string) => (error: unknown) =>
    toast({ title: getErrorMessage(error, fallback), variant: "destructive" });
  const refresh = () => queryClient.invalidateQueries({ queryKey: LIST_KEY });

  const save = useMutation({
    mutationFn: async ({ name, description, manifest, parameters }: Draft) => {
      if (viewing) {
        await api.addCommonTemplateVersion({ templateId: viewing.templateId, manifest, parameters });
        return viewing.name;
      }
      await api.createCommonTemplate({ name, description, manifest, parameters });
      return name;
    },
    onSuccess: async (name) => {
      setViewing(null);
      toast({ title: t("operatorManifestTemplates.saved", { name }) });
      await refresh();
    },
    onError: fail(t("operatorManifestTemplates.saveFailed")),
  });
  const remove = useMutation({
    mutationFn: async (row: Row) => {
      await api.deleteCommonTemplate({ templateId: row.templateId });
      return row;
    },
    onSuccess: async (row) => {
      if (viewing?.templateId === row.templateId) setViewing(null);
      toast({ title: t("operatorManifestTemplates.deleted", { name: row.name }) });
      await refresh();
    },
    onError: fail(t("operatorManifestTemplates.deleteFailed")),
    onSettled: () => setDoomed(null),
  });

  const columns: readonly DataTableColumn<Row>[] = [
    { id: "name", header: t("operatorManifestTemplates.name"), sortValue: (r) => r.name, cell: (r) => r.name },
    {
      id: "description",
      header: t("operatorManifestTemplates.summary"),
      cell: (r) => <span className="whitespace-pre-wrap">{r.description}</span>,
    },
    { id: "version", header: t("operatorManifestTemplates.version"), cell: (r) => r.latestVersion },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (r) => (
        <div className="flex gap-2">
          <Button
            variant="outline"
            size="sm"
            aria-label={t("operatorManifestTemplates.viewLabel", { name: r.name })}
            onClick={() => setViewing(r)}
          >
            {t("operatorManifestTemplates.view")}
          </Button>
          <Button
            variant="outline"
            size="sm"
            aria-label={t("operatorManifestTemplates.deleteLabel", { name: r.name })}
            onClick={() => setDoomed(r)}
          >
            {t("operatorManifestTemplates.delete")}
          </Button>
        </div>
      ),
    },
  ];

  return (
    <div className="p-8 space-y-8">
      <PageHeader
        title={t("operatorManifestTemplates.title")}
        description={t("operatorManifestTemplates.description")}
        className="pb-0"
      />
      {list.isError ? (
        <LoadError
          title={t("operatorManifestTemplates.loadFailed")}
          error={list.error}
          onRetry={() => list.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={list.data?.templates ?? []}
          getRowId={(r) => r.templateId}
          labels={tableLabels}
          loading={list.isPending}
          emptyState={<EmptyState title={t("operatorManifestTemplates.empty")} />}
        />
      )}

      {version.isError && (
        <p role="alert" className="text-destructive">
          {getErrorMessage(version.error, t("operatorManifestTemplates.loadFailed"))}
        </p>
      )}
      {(viewing === null || version.data) && (
        // Keyed so that choosing a template starts the form from its content.
        <TemplateForm
          key={viewing ? `${viewing.templateId}-${version.data?.version}` : "new"}
          name={viewing?.name}
          version={viewing ? (version.data ?? undefined) : undefined}
          pending={save.isPending}
          onSave={(draft) => save.mutate(draft)}
          onCancel={() => setViewing(null)}
        />
      )}

      <ConfirmDialog
        open={doomed !== null}
        onOpenChange={(open) => !open && setDoomed(null)}
        title={t("operatorManifestTemplates.deleteTitle", { name: doomed?.name ?? "" })}
        description={t("operatorManifestTemplates.deleteDescription")}
        confirmLabel={t("operatorManifestTemplates.delete")}
        cancelLabel={t("common.cancel")}
        pending={remove.isPending}
        onConfirm={() => doomed && remove.mutate(doomed)}
      />
    </div>
  );
}
