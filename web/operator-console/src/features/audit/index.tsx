import { useAuth } from "@minerva/auth";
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
  timestampFromDateInput,
  useCursorPages,
  useTableLabels,
} from "@minerva/shell";
import { DataTable, type DataTableColumn, EmptyState, PageHeader, StatusBadge } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";
import { useSearchParams } from "react-router-dom";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";

interface AuditEventRow {
  auditEventId: string;
  occurTime?: { seconds: bigint | number };
  actorType: number;
  actorId: string;
  action: string;
  resourceType: string;
  resourceId: string;
  outcome: number;
  sourceService: string;
}

// The server caps a page well below this; the table must never add a second pager on top of ours.
const TABLE_PAGE_SIZE = 500;
const MILLIS_PER_SECOND = 1000;

/**
 * Internal-scope audit event browser (audit-log-design.md 3.4節,
 * docs/todo/audit-log-implementation-todo.md Phase 8's "内部SAのイベントの照会").
 * Reads AuditPlatformAdminService.ListPlatformAuditEvents, which is fixed to the
 * internal Project (services/audit/platform_server.go) - unlike Tenant
 * Console's AuditEventList, there is no project selector and no retention
 * policy notice (the internal Project's retention_class is 365d fixed and
 * archiving is not offered for it, same doc, Phase 4's retention item). The
 * filters live in the URL, so a copied link reproduces the view.
 */
export default function AuditFeature(): React.ReactElement {
  const { t } = useTranslation();
  const auth = useAuth();
  const apiClients = buildOperatorApiClients(auth);
  const [params, setParams] = useSearchParams();
  const tableLabels = useTableLabels(t("audit.filter"));

  const filters: AuditFilters = {
    actorId: params.get("actorId") ?? "",
    actorType: actorTypeFromParam(params.get("actorType") ?? ""),
    action: params.get("action") ?? "",
    resourceType: params.get("resourceType") ?? "",
    resourceId: params.get("resourceId") ?? "",
    outcome: outcomeFromParam(params.get("outcome") ?? ""),
    from: params.get("from") ?? "",
    to: params.get("to") ?? "",
    operatorOnly: false,
  };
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
    queryKey: ["platform-audit-events", filterKey, pages.token],
    queryFn: async () =>
      await apiClients.auditPlatform.listPlatformAuditEvents({
        actorId: filters.actorId,
        actorType: filters.actorType,
        action: filters.action,
        resourceType: filters.resourceType,
        resourceId: filters.resourceId,
        outcome: filters.outcome,
        startTime: timestampFromDateInput(filters.from),
        endTime: timestampFromDateInput(filters.to),
        pageToken: pages.token,
      }),
  });
  const events: readonly AuditEventRow[] = eventsQuery.data?.events ?? [];

  const columns: readonly DataTableColumn<AuditEventRow>[] = [
    {
      id: "occurredAt",
      header: t("audit.occurredAt"),
      cell: (row) =>
        row.occurTime ? formatDateTime(Number(row.occurTime.seconds) * MILLIS_PER_SECOND, currentLocale()) : "",
    },
    {
      id: "actor",
      header: t("audit.actor"),
      cell: (row) => `${t(ACTOR_TYPE_LABEL_KEYS[row.actorType] ?? "audit.actorUnknown")} ${row.actorId}`,
    },
    { id: "action", header: t("audit.action"), cell: (row) => <span className="font-mono text-xs">{row.action}</span> },
    { id: "resource", header: t("audit.resource"), cell: (row) => `${row.resourceType}/${row.resourceId}` },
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
      <PageHeader title={t("audit.title")} description={t("operatorAudit.description")} />

      <AuditFilterForm filters={filters} onChange={setFilter} showOperatorOnly={false} />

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
          <CursorPager pages={pages} nextToken={eventsQuery.data?.nextPageToken ?? ""} />
        </>
      )}
    </div>
  );
}
