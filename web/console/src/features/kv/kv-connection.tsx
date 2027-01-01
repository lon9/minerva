import { getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError } from "@minerva/shell";
import { Button, Card, CardContent, ConfirmDialog, Skeleton, useToast } from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { invalidateKVStores, useKVContext } from "./kv-context";

function Fact({
  label,
  className,
  children,
}: {
  label: string;
  className?: string;
  children: React.ReactNode;
}): React.ReactElement {
  return (
    <div className={className}>
      <dt className="text-sm text-muted-foreground">{label}</dt>
      <dd className="mt-0.5 break-all text-sm font-medium">{children}</dd>
    </div>
  );
}

// The connection info never holds a password. The password is read only when the user asks to
// copy it (every read is audited server-side) and goes straight to the clipboard: it is never
// kept in state or rendered.
export function KVConnection(): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const { projectId, environmentId } = useCurrentProject();
  const { store, apiClients } = useKVContext();
  const [confirmingRotate, setConfirmingRotate] = useState(false);
  const request = { projectId, environmentId, kvStoreId: store.kvStoreId };

  const infoQuery = useQuery({
    queryKey: ["kv-connection", projectId, environmentId, store.kvStoreId],
    queryFn: async () => await apiClients.kvAdmin.getConnectionInfo(request),
  });

  const copyMutation = useMutation({
    mutationFn: async (what: "password" | "uri") => {
      const credentials = await apiClients.kvAdmin.readKVCredentials(request);
      await navigator.clipboard.writeText(what === "password" ? credentials.password : credentials.uri);
      return what;
    },
    onSuccess: (what) =>
      toast({ title: t(what === "password" ? "kv.connection.passwordCopied" : "kv.connection.uriCopied") }),
    onError: (error) => toast({ title: getErrorMessage(error, t("kv.connection.copyFailed")), variant: "destructive" }),
  });

  const rotateMutation = useMutation({
    mutationFn: async () => await apiClients.kvAdmin.rotateKVCredentials(request),
    onSuccess: (response) => {
      setConfirmingRotate(false);
      const revisions = response.referencingConfigRevisions;
      toast({
        title: t("kv.connection.rotate.done"),
        description:
          revisions.length === 0
            ? undefined
            : t("kv.connection.rotate.doneWithRevisions", { revisions: revisions.join(", ") }),
      });
      void invalidateKVStores(queryClient);
    },
    onError: (error) => {
      setConfirmingRotate(false);
      toast({ title: getErrorMessage(error, t("kv.connection.rotate.failed")), variant: "destructive" });
    },
  });

  if (infoQuery.isError)
    return (
      <LoadError title={t("kv.connection.loadFailed")} error={infoQuery.error} onRetry={() => infoQuery.refetch()} />
    );
  const info = infoQuery.data;
  if (info === undefined) return <Skeleton className="h-40 w-full max-w-3xl" />;

  return (
    <div className="grid max-w-3xl gap-6">
      <p className="text-sm text-muted-foreground">{t("kv.connection.notice")}</p>
      <Card>
        <CardContent className="pt-6">
          <dl className="grid gap-4 sm:grid-cols-2">
            <Fact label={t("kv.connection.host")}>{info.host}</Fact>
            <Fact label={t("kv.connection.port")}>{info.port}</Fact>
            <Fact label={t("kv.connection.user")}>{info.user}</Fact>
            <Fact className="sm:col-span-2" label={t("kv.connection.uri")}>
              {info.uri}
            </Fact>
            <Fact className="sm:col-span-2" label={t("kv.connection.caCert")}>
              <details>
                <summary className="cursor-pointer">{t("kv.connection.showPem")}</summary>
                <pre className="whitespace-pre-wrap text-xs">{info.caCert}</pre>
              </details>
            </Fact>
          </dl>
        </CardContent>
      </Card>
      <div className="flex flex-wrap gap-2">
        <Button disabled={copyMutation.isPending} onClick={() => copyMutation.mutate("password")}>
          {t("kv.connection.copyPassword")}
        </Button>
        <Button variant="outline" disabled={copyMutation.isPending} onClick={() => copyMutation.mutate("uri")}>
          {t("kv.connection.copyUri")}
        </Button>
        <Button variant="outline" onClick={() => setConfirmingRotate(true)}>
          {t("kv.connection.rotate.action")}
        </Button>
      </div>
      <ConfirmDialog
        open={confirmingRotate}
        onOpenChange={setConfirmingRotate}
        title={t("kv.connection.rotate.confirmTitle")}
        description={t("kv.connection.rotate.confirmDescription")}
        confirmLabel={t("kv.connection.rotate.confirm")}
        cancelLabel={t("common.cancel")}
        pending={rotateMutation.isPending}
        onConfirm={() => rotateMutation.mutate()}
      />
    </div>
  );
}
