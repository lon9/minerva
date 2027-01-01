import { type ApiClients, getErrorMessage, type Secret, type SecretVersion } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, TimestampCell, useTableLabels } from "@minerva/shell";
import {
  Button,
  ConfirmDialog,
  DataTable,
  type DataTableColumn,
  EmptyState,
  FormDialog,
  FormField,
  StatusBadge,
  Textarea,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { stateKey, VERSIONS_KEY } from "./model";

type Change = "enable" | "disable" | "destroy";

const TONES = { enabled: "success", disabled: "warning", destroyed: "neutral" } as const;

/**
 * The versions of a live secret. A value is read only when the user asks to copy it (every read is
 * audited server-side) and goes straight to the clipboard: it is never kept in state, in the query
 * cache or in the DOM. A typed value is cleared as soon as it is sent.
 */
export function SecretVersions({ apiClients, secret }: { apiClients: ApiClients; secret: Secret }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { projectId } = useCurrentProject();
  const target = { projectId, secretId: secret.secretId };
  const [addOpen, setAddOpen] = useState(false);
  const [value, setValue] = useState("");
  const [addError, setAddError] = useState("");
  const [confirming, setConfirming] = useState<{ change: "disable" | "destroy"; version: number } | null>(null);
  const tableLabels = useTableLabels(t("secrets.versions.title"));

  const versionsQuery = useQuery({
    queryKey: [VERSIONS_KEY, projectId, secret.secretId],
    queryFn: async () => (await apiClients.secretAdmin.listSecretVersions({ ...target, pageSize: 200 })).versions,
  });
  const invalidate = (): void => void queryClient.invalidateQueries({ queryKey: [VERSIONS_KEY] });

  // The value is passed through a closure, not as mutation variables, which the cache would keep.
  const addMutation = useMutation({
    mutationFn: async () => {
      const data = new TextEncoder().encode(value);
      setValue("");
      return await apiClients.secretAdmin.addSecretVersion({ ...target, data });
    },
    onSuccess: (added) => {
      setAddOpen(false);
      toast({ title: t("secrets.versions.added", { version: added.version }) });
      invalidate();
    },
    onError: (error) => setAddError(getErrorMessage(error, t("secrets.versions.addFailed"))),
  });

  const copyMutation = useMutation({
    mutationFn: async (version: number): Promise<boolean> => {
      const res = await apiClients.secretAdmin.accessSecretVersion({ projectId, secretName: secret.name, version });
      let text: string;
      try {
        text = new TextDecoder("utf-8", { fatal: true }).decode(res.data);
      } catch {
        return false;
      }
      await navigator.clipboard.writeText(text);
      return true;
    },
    onSuccess: (copied) =>
      toast(
        copied
          ? { title: t("secrets.versions.copied") }
          : { title: t("secrets.versions.binary"), variant: "destructive" },
      ),
    onError: (error) =>
      toast({ title: getErrorMessage(error, t("secrets.versions.copyFailed")), variant: "destructive" }),
  });

  const stateMutation = useMutation({
    mutationFn: async ({ change, version }: { change: Change; version: number }) => {
      const request = { ...target, version };
      if (change === "enable") return await apiClients.secretAdmin.enableSecretVersion(request);
      if (change === "disable") return await apiClients.secretAdmin.disableSecretVersion(request);
      return await apiClients.secretAdmin.destroySecretVersion(request);
    },
    onSuccess: invalidate,
    onError: (error) =>
      toast({ title: getErrorMessage(error, t("secrets.versions.stateFailed")), variant: "destructive" }),
    onSettled: () => setConfirming(null),
  });

  const openAdd = (): void => {
    setValue("");
    setAddError("");
    setAddOpen(true);
  };

  const columns: readonly DataTableColumn<SecretVersion>[] = [
    { id: "version", header: t("secrets.versions.version"), cell: (row) => row.version },
    {
      id: "state",
      header: t("secrets.versions.state"),
      cell: (row) => (
        <StatusBadge tone={TONES[stateKey(row.state)]}>{t(`secrets.state.${stateKey(row.state)}`)}</StatusBadge>
      ),
    },
    { id: "created", header: t("common.created"), cell: (row) => <TimestampCell timestamp={row.createTime} /> },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) => {
        const state = stateKey(row.state);
        if (state === "destroyed") return null;
        return (
          <div className="flex flex-wrap justify-end gap-2">
            {state === "enabled" ? (
              <>
                <Button
                  size="sm"
                  variant="outline"
                  disabled={copyMutation.isPending}
                  onClick={() => copyMutation.mutate(row.version)}
                >
                  {t("secrets.versions.copy")}
                </Button>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => setConfirming({ change: "disable", version: row.version })}
                >
                  {t("secrets.versions.disable")}
                </Button>
              </>
            ) : (
              <Button
                size="sm"
                variant="outline"
                onClick={() => stateMutation.mutate({ change: "enable", version: row.version })}
              >
                {t("secrets.versions.enable")}
              </Button>
            )}
            <Button
              size="sm"
              variant="outline"
              onClick={() => setConfirming({ change: "destroy", version: row.version })}
            >
              {t("secrets.versions.destroy")}
            </Button>
          </div>
        );
      },
    },
  ];

  return (
    <section aria-label={t("secrets.versions.title")} className="grid gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-lg font-semibold">{t("secrets.versions.title")}</h2>
        <div className="flex gap-2">
          <Button variant="outline" disabled={copyMutation.isPending} onClick={() => copyMutation.mutate(0)}>
            {t("secrets.versions.copyLatest")}
          </Button>
          <Button onClick={openAdd}>{t("secrets.versions.add")}</Button>
        </div>
      </div>

      {versionsQuery.isError ? (
        <LoadError
          title={t("secrets.versions.loadFailed")}
          error={versionsQuery.error}
          onRetry={() => versionsQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={versionsQuery.data ?? []}
          ariaLabel={t("secrets.versions.title")}
          getRowId={(row) => String(row.version)}
          labels={tableLabels}
          loading={versionsQuery.isPending}
          emptyState={
            <EmptyState title={t("secrets.versions.empty")} description={t("secrets.versions.emptyDescription")} />
          }
        />
      )}

      <FormDialog
        open={addOpen}
        onOpenChange={(open) => {
          setAddOpen(open);
          if (!open) setValue("");
        }}
        title={t("secrets.versions.add")}
        submitLabel={t("common.add")}
        cancelLabel={t("common.cancel")}
        closeLabel={t("common.close")}
        submitDisabled={value === ""}
        pending={addMutation.isPending}
        onSubmit={() => {
          setAddError("");
          addMutation.mutate();
        }}
      >
        <FormField label={t("secrets.versions.valueLabel")} hint={t("secrets.versions.valueHint")} error={addError}>
          {(props) => (
            <Textarea
              {...props}
              value={value}
              onChange={(e) => setValue(e.target.value)}
              autoComplete="off"
              spellCheck={false}
              rows={4}
              className="font-mono"
            />
          )}
        </FormField>
      </FormDialog>

      <ConfirmDialog
        open={confirming !== null}
        onOpenChange={(open) => {
          if (!open) setConfirming(null);
        }}
        title={t(`secrets.versions.${confirming?.change ?? "destroy"}Title`, { version: confirming?.version ?? 0 })}
        description={t(`secrets.versions.${confirming?.change ?? "destroy"}Description`)}
        confirmLabel={t(`secrets.versions.${confirming?.change ?? "destroy"}`)}
        cancelLabel={t("common.cancel")}
        pending={stateMutation.isPending}
        onConfirm={() => {
          if (confirming) stateMutation.mutate(confirming);
        }}
      />
    </section>
  );
}
