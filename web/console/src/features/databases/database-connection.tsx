import { getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError } from "@minerva/shell";
import { Button, Card, CardContent, ConfirmDialog, Skeleton, useToast } from "@minerva/ui";
import { useMutation, useQuery } from "@tanstack/react-query";
import React, { useState } from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { useDatabaseContext } from "./database-context";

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
export function DatabaseConnection(): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const { projectId, environmentId } = useCurrentProject();
  const { db, apiClients } = useDatabaseContext();
  const [confirmingRotate, setConfirmingRotate] = useState(false);
  const request = { projectId, environmentId, databaseId: db.databaseId };

  const infoQuery = useQuery({
    queryKey: ["database-connection", projectId, environmentId, db.databaseId],
    queryFn: async () => await apiClients.databaseAdmin.getConnectionInfo(request),
  });

  const copyMutation = useMutation({
    mutationFn: async (what: "password" | "uri") => {
      const credentials = await apiClients.databaseAdmin.readDatabaseCredentials(request);
      await navigator.clipboard.writeText(what === "password" ? credentials.password : credentials.uri);
      return what;
    },
    onSuccess: (what) =>
      toast({
        title: t(what === "password" ? "databases.connection.passwordCopied" : "databases.connection.uriCopied"),
      }),
    onError: (error) =>
      toast({ title: getErrorMessage(error, t("databases.connection.copyFailed")), variant: "destructive" }),
  });

  const rotateMutation = useMutation({
    mutationFn: async () => await apiClients.databaseAdmin.rotateDatabaseCredentials(request),
    onSuccess: (response) => {
      setConfirmingRotate(false);
      const revisions = response.referencingConfigRevisions;
      toast({
        title: t("databases.connection.rotate.done"),
        description:
          revisions.length === 0
            ? undefined
            : t("databases.connection.rotate.doneWithRevisions", { revisions: revisions.join(", ") }),
      });
    },
    onError: (error) => {
      setConfirmingRotate(false);
      toast({ title: getErrorMessage(error, t("databases.connection.rotate.failed")), variant: "destructive" });
    },
  });

  if (infoQuery.isError)
    return (
      <LoadError
        title={t("databases.connection.loadFailed")}
        error={infoQuery.error}
        onRetry={() => infoQuery.refetch()}
      />
    );
  const info = infoQuery.data;
  if (info === undefined) return <Skeleton className="h-40 w-full max-w-3xl" />;

  return (
    <div className="grid max-w-3xl gap-6">
      <p className="text-sm text-muted-foreground">{t("databases.connection.notice")}</p>
      <Card>
        <CardContent className="pt-6">
          <dl className="grid gap-4 sm:grid-cols-2">
            <Fact label={t("databases.connection.host")}>{info.host}</Fact>
            <Fact label={t("databases.connection.port")}>{info.port}</Fact>
            <Fact label={t("databases.connection.database")}>{info.dbname}</Fact>
            <Fact label={t("databases.connection.user")}>{info.user}</Fact>
            <Fact className="sm:col-span-2" label={t("databases.connection.uri")}>
              {info.uri}
            </Fact>
            <Fact className="sm:col-span-2" label={t("databases.connection.caCert")}>
              <details>
                <summary className="cursor-pointer">{t("databases.connection.showPem")}</summary>
                <pre className="whitespace-pre-wrap text-xs">{info.caCert}</pre>
              </details>
            </Fact>
          </dl>
        </CardContent>
      </Card>
      <div className="flex flex-wrap gap-2">
        <Button disabled={copyMutation.isPending} onClick={() => copyMutation.mutate("password")}>
          {t("databases.connection.copyPassword")}
        </Button>
        <Button variant="outline" disabled={copyMutation.isPending} onClick={() => copyMutation.mutate("uri")}>
          {t("databases.connection.copyUri")}
        </Button>
        <Button variant="outline" onClick={() => setConfirmingRotate(true)}>
          {t("databases.connection.rotate.action")}
        </Button>
      </div>
      <ConfirmDialog
        open={confirmingRotate}
        onOpenChange={setConfirmingRotate}
        title={t("databases.connection.rotate.confirmTitle")}
        description={t("databases.connection.rotate.confirmDescription")}
        confirmLabel={t("databases.connection.rotate.confirm")}
        cancelLabel={t("common.cancel")}
        pending={rotateMutation.isPending}
        onConfirm={() => rotateMutation.mutate()}
      />
    </div>
  );
}
