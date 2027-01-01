import { ActorType, type ApiClients, PrincipalType } from "@minerva/api-client";
import { currentLocale, formatDateTime, useTranslation } from "@minerva/i18n";
import {
  ACTOR_TYPE_LABEL_KEYS,
  AuditFilterForm,
  type AuditFilters,
  actorTypeFromParam,
  CursorPager,
  LoadError,
  OUTCOME_LABEL_KEYS,
  OUTCOME_TONES,
  outcomeFromParam,
  ShortIdCell,
  timestampFromDateInput,
  useCursorPages,
  useTableLabels,
} from "@minerva/shell";
import { DataTable, type DataTableColumn, EmptyState, PageHeader, StatusBadge, tableLinkClassName } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { usePrincipalNames } from "../iam/use-principal-names";
import { auditResourceTarget } from "./audit-resource-target";

interface ProtoTimestamp {
  seconds: bigint | number;
}

interface AuditEventRow {
  auditEventId: string;
  occurTime?: ProtoTimestamp;
  actorType: number;
  actorId: string;
  action: string;
  resourceType: string;
  resourceId: string;
  outcome: number;
  sourceService: string;
  metadata: string;
}

// Only users and service accounts are named by IAM within a Project's scope; other Actors (Operator, system) stay ids.
const PRINCIPAL_TYPE_BY_ACTOR: Readonly<Record<number, PrincipalType>> = {
  [ActorType.USER]: PrincipalType.USER,
  [ActorType.SERVICE_ACCOUNT]: PrincipalType.SERVICE_ACCOUNT,
};

// The server caps a page well below this; the table must never add a second pager on top of ours.
const TABLE_PAGE_SIZE = 500;

export function AuditEventList({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { projectId } = useCurrentProject();
  const { org } = useParams();
  const [params, setParams] = useSearchParams();
  const tableLabels = useTableLabels(t("audit.filter"));
  const principalName = usePrincipalNames(apiClients, projectId);

  const filters: AuditFilters = {
    actorId: params.get("actorId") ?? "",
    actorType: actorTypeFromParam(params.get("actorType") ?? ""),
    action: params.get("action") ?? "",
    resourceType: params.get("resourceType") ?? "",
    resourceId: params.get("resourceId") ?? "",
    outcome: outcomeFromParam(params.get("outcome") ?? ""),
    from: params.get("from") ?? "",
    to: params.get("to") ?? "",
    operatorOnly: params.get("operatorOnly") === "1",
  };
  const effectiveActorType = filters.operatorOnly ? ActorType.OPERATOR : filters.actorType;

  const filterKey = params.toString();
  const pages = useCursorPages(filterKey);

  const setFilter = (name: string, value: string): void => {
    setParams(
      (current) => {
        const next = new URLSearchParams(current);
        if (value) next.set(name, value);
        else next.delete(name);
        return next;
      },
      { replace: true },
    );
  };

  const eventsQuery = useQuery({
    queryKey: ["audit-events", projectId, filterKey, pages.token],
    queryFn: async () =>
      await apiClients.audit.listAuditEvents({
        projectId,
        actorId: filters.actorId,
        actorType: effectiveActorType,
        action: filters.action,
        resourceType: filters.resourceType,
        resourceId: filters.resourceId,
        outcome: filters.outcome,
        startTime: timestampFromDateInput(filters.from),
        endTime: timestampFromDateInput(filters.to),
        pageToken: pages.token,
      }),
    enabled: projectId !== "",
  });
  const events: readonly AuditEventRow[] = eventsQuery.data?.events ?? [];
  const nextPageToken = eventsQuery.data?.nextPageToken ?? "";

  const retentionQuery = useQuery({
    queryKey: ["audit-retention-policy", projectId],
    queryFn: async () => await apiClients.audit.getRetentionPolicy({ projectId }),
    enabled: projectId !== "",
  });

  const columns: readonly DataTableColumn<AuditEventRow>[] = [
    {
      id: "occurredAt",
      header: t("audit.occurredAt"),
      cell: (row) => (row.occurTime ? formatDateTime(Number(row.occurTime.seconds) * 1000, currentLocale()) : ""),
    },
    {
      id: "actor",
      header: t("audit.actor"),
      cell: (row) => {
        const principalType = PRINCIPAL_TYPE_BY_ACTOR[row.actorType];
        const name =
          principalType === undefined ? row.actorId : principalName({ principalType, principalId: row.actorId });
        return (
          <span className="inline-flex flex-wrap items-center gap-1">
            {name !== row.actorId ? name : t(ACTOR_TYPE_LABEL_KEYS[row.actorType] ?? "audit.actorUnknown")}
            <ShortIdCell id={row.actorId} />
          </span>
        );
      },
    },
    { id: "action", header: t("audit.action"), cell: (row) => <span className="font-mono text-xs">{row.action}</span> },
    {
      id: "resource",
      header: t("audit.resource"),
      cell: (row) => {
        const target = auditResourceTarget({
          resourceType: row.resourceType,
          resourceId: row.resourceId,
          metadata: row.metadata,
          projectId,
          org,
        });
        return (
          <span className="inline-flex flex-wrap items-center gap-1">
            {target ? (
              <Link to={target.path} className={tableLinkClassName}>
                {row.resourceType}
              </Link>
            ) : (
              row.resourceType
            )}
            <ShortIdCell id={row.resourceId} />
          </span>
        );
      },
    },
    {
      id: "outcome",
      header: t("audit.outcome"),
      cell: (row) => (
        <StatusBadge tone={OUTCOME_TONES[row.outcome] ?? "neutral"}>
          {t(OUTCOME_LABEL_KEYS[row.outcome] ?? "audit.outcomeUnknown")}
        </StatusBadge>
      ),
    },
    { id: "source", header: t("audit.source"), cell: (row) => row.sourceService },
  ];

  return (
    <div className="p-8">
      <PageHeader title={t("audit.title")} description={t("audit.description")} />

      {retentionQuery.data && !retentionQuery.data.archiveEnabled && (
        <p role="status" className="mb-4 rounded-md bg-warning-muted p-4 text-sm text-warning">
          {t("audit.archiveDisabled")}
        </p>
      )}

      <AuditFilterForm filters={filters} onChange={setFilter} />

      {eventsQuery.isError ? (
        <LoadError title={t("audit.loadFailed")} error={eventsQuery.error} onRetry={() => eventsQuery.refetch()} />
      ) : (
        <>
          <DataTable
            columns={columns}
            data={events}
            getRowId={(row) => row.auditEventId}
            labels={tableLabels}
            pageSize={TABLE_PAGE_SIZE}
            loading={eventsQuery.isPending}
            emptyState={<EmptyState title={t("audit.empty")} description={t("audit.emptyDescription")} />}
          />
          <CursorPager pages={pages} nextToken={nextPageToken} />
        </>
      )}
    </div>
  );
}
