import { getErrorMessage, type OperatorApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useTableLabels } from "@minerva/shell";
import {
  Button,
  ConfirmDialog,
  DataTable,
  type DataTableColumn,
  EmptyState,
  FormField,
  Input,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";

type RoutingApi = OperatorApiClients["routingPlatform"];
type BlockedHostname = Awaited<ReturnType<RoutingApi["listBlockedHostnames"]>>["blockedHostnames"][number];

const BLOCKLIST_KEY = ["routing-blocklist"];

/** Hostnames no Project may attach, with the reason recorded for the Operators. */
export function BlocklistSection({ api }: { api: RoutingApi }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const tableLabels = useTableLabels(t("operatorCustomDomains.blocklist.filter"));
  const [hostname, setHostname] = useState("");
  const [reason, setReason] = useState("");
  const [toUnblock, setToUnblock] = useState<BlockedHostname | null>(null);

  const blocklistQuery = useQuery({
    queryKey: BLOCKLIST_KEY,
    queryFn: () => api.listBlockedHostnames({}),
    refetchOnWindowFocus: false,
  });

  const refresh = (): Promise<void> => queryClient.invalidateQueries({ queryKey: BLOCKLIST_KEY });

  const blockMutation = useMutation({
    mutationFn: async () => {
      const blocked = hostname.trim();
      await api.blockHostname({ hostname: blocked, reason: reason.trim() });
      return blocked;
    },
    onSuccess: async (blocked) => {
      setHostname("");
      setReason("");
      toast({ title: t("operatorCustomDomains.blocklist.blocked", { hostname: blocked }) });
      await refresh();
    },
    onError: (error) =>
      toast({
        title: getErrorMessage(error, t("operatorCustomDomains.blocklist.blockFailed")),
        variant: "destructive",
      }),
  });

  const unblockMutation = useMutation({
    mutationFn: async (blocked: BlockedHostname) => {
      await api.unblockHostname({ hostname: blocked.hostname });
      return blocked;
    },
    onSuccess: async (blocked) => {
      toast({ title: t("operatorCustomDomains.blocklist.unblocked", { hostname: blocked.hostname }) });
      await refresh();
    },
    onError: (error) =>
      toast({
        title: getErrorMessage(error, t("operatorCustomDomains.blocklist.unblockFailed")),
        variant: "destructive",
      }),
    onSettled: () => setToUnblock(null),
  });

  const columns: readonly DataTableColumn<BlockedHostname>[] = [
    {
      id: "hostname",
      header: t("operatorCustomDomains.hostname"),
      sortValue: (b) => b.hostname,
      cell: (b) => <span className="font-mono text-sm">{b.hostname}</span>,
    },
    { id: "reason", header: t("operatorCustomDomains.reason"), cell: (b) => b.reason },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (b) => (
        <Button
          variant="outline"
          size="sm"
          aria-label={t("operatorCustomDomains.blocklist.unblockLabel", { hostname: b.hostname })}
          onClick={() => setToUnblock(b)}
        >
          {t("operatorCustomDomains.blocklist.unblock")}
        </Button>
      ),
    },
  ];

  return (
    <section aria-label={t("operatorCustomDomains.blocklist.title")} className="space-y-4">
      <h2 className="text-xl font-semibold">{t("operatorCustomDomains.blocklist.title")}</h2>
      <form
        className="flex flex-wrap items-end gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          blockMutation.mutate();
        }}
      >
        <div className="w-64">
          <FormField label={t("operatorCustomDomains.blocklist.hostnameToBlock")}>
            {(controlProps) => (
              <Input {...controlProps} value={hostname} onChange={(e) => setHostname(e.target.value)} />
            )}
          </FormField>
        </div>
        <div className="w-64">
          <FormField label={t("operatorCustomDomains.blocklist.blockReason")}>
            {(controlProps) => <Input {...controlProps} value={reason} onChange={(e) => setReason(e.target.value)} />}
          </FormField>
        </div>
        <Button type="submit" disabled={blockMutation.isPending || hostname.trim() === "" || reason.trim() === ""}>
          {t("operatorCustomDomains.blocklist.block")}
        </Button>
      </form>

      {blocklistQuery.isError ? (
        <LoadError
          title={t("operatorCustomDomains.blocklist.loadFailed")}
          error={blocklistQuery.error}
          onRetry={() => blocklistQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={blocklistQuery.data?.blockedHostnames ?? []}
          getRowId={(b) => b.hostname}
          labels={tableLabels}
          loading={blocklistQuery.isPending}
          emptyState={<EmptyState title={t("operatorCustomDomains.blocklist.empty")} />}
        />
      )}

      <ConfirmDialog
        open={toUnblock !== null}
        onOpenChange={(open) => !open && setToUnblock(null)}
        title={t("operatorCustomDomains.blocklist.unblockTitle")}
        description={t("operatorCustomDomains.blocklist.unblockDescription", { hostname: toUnblock?.hostname ?? "" })}
        confirmLabel={t("operatorCustomDomains.blocklist.unblock")}
        cancelLabel={t("common.cancel")}
        destructive={false}
        pending={unblockMutation.isPending}
        onConfirm={() => toUnblock && unblockMutation.mutate(toUnblock)}
      />
    </section>
  );
}
