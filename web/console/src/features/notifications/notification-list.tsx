import { type ApiClients, type Notification, Severity } from "@minerva/api-client";
import { currentLocale, formatDateTime, useTranslation } from "@minerva/i18n";
import { CursorPager, LoadError, useCursorPages, useTableLabels } from "@minerva/shell";
import {
  Button,
  DataTable,
  type DataTableColumn,
  EmptyState,
  FormField,
  PageHeader,
  Select,
  StatusBadge,
  type StatusTone,
  tableLinkClassName,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React from "react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import { notificationTarget } from "./notification-target";

/** Sentinel for "no filter": Radix Select cannot hold an empty value. */
const ALL = "all";
// The server caps a page well below this; the table must never add a second pager on top of ours.
const TABLE_PAGE_SIZE = 500;

// URL values are readable names, not proto numbers, so links survive enum renumbering.
const SEVERITY_BY_PARAM: Record<string, Severity> = {
  info: Severity.INFO,
  warning: Severity.WARNING,
  error: Severity.ERROR,
};

const SEVERITY_LABEL_KEYS: Record<number, string> = {
  [Severity.INFO]: "notifications.severityInfo",
  [Severity.WARNING]: "notifications.severityWarning",
  [Severity.ERROR]: "notifications.severityError",
};

const SEVERITY_TONES: Record<number, StatusTone> = {
  [Severity.INFO]: "info",
  [Severity.WARNING]: "warning",
  [Severity.ERROR]: "destructive",
};

// NotificationList is the Web Console's dedicated notification page
// (2026-09-24 decision: unlike NotificationBell's quick dropdown, this page
// gets the severity/unread filter controls). It calls ListNotifications
// directly with min_severity/unread_only rather than the unfiltered
// listNotifications({}) the bell uses; filters live in the URL query and the
// server's keyset cursor drives Previous/Next.
export function NotificationList({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const [params, setParams] = useSearchParams();
  const tableLabels = useTableLabels(t("notifications.filter"));
  const { org } = useParams();
  const queryClient = useQueryClient();

  const severityParam = params.get("minSeverity") ?? "";
  const minSeverity = SEVERITY_BY_PARAM[severityParam] ?? Severity.UNSPECIFIED;
  const unreadOnly = params.get("unread") === "1";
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

  const listQuery = useQuery({
    queryKey: ["notifications-page", filterKey, pages.token],
    queryFn: async () =>
      await apiClients.notification.listNotifications({ minSeverity, unreadOnly, pageToken: pages.token }),
  });
  const notifications: readonly Notification[] = listQuery.data?.notifications ?? [];

  // The bell and the unread badge read other queries, so refresh those too.
  const refreshAfterRead = (): void => {
    void queryClient.invalidateQueries({ queryKey: ["notifications-page"] });
    void queryClient.invalidateQueries({ queryKey: ["notification-unread-count"] });
    void queryClient.invalidateQueries({ queryKey: ["notifications-list"] });
  };
  const markAsRead = useMutation({
    mutationFn: async (notificationId: string) => await apiClients.notification.markAsRead({ notificationId }),
    onSuccess: refreshAfterRead,
  });
  const markAllAsRead = useMutation({
    mutationFn: async () => await apiClients.notification.markAllAsRead({}),
    onSuccess: refreshAfterRead,
  });

  const columns: readonly DataTableColumn<Notification>[] = [
    {
      id: "occurredAt",
      header: t("notifications.occurredAt"),
      cell: (row) => (row.occurTime ? formatDateTime(Number(row.occurTime.seconds) * 1000, currentLocale()) : ""),
    },
    {
      id: "severity",
      header: t("notifications.severity"),
      cell: (row) => (
        <StatusBadge tone={SEVERITY_TONES[row.severity] ?? "neutral"}>
          {t(SEVERITY_LABEL_KEYS[row.severity] ?? "notifications.severityUnknown")}
        </StatusBadge>
      ),
    },
    {
      id: "event",
      header: t("notifications.event"),
      cell: (row) => <span className="font-mono text-xs">{row.eventType}</span>,
    },
    {
      id: "target",
      header: t("notifications.target"),
      cell: (row) => {
        const target = notificationTarget({ payload: row.payload, projectId: row.projectId, org });
        if (!target) return <span className="text-muted-foreground">{t("notifications.noTarget")}</span>;
        return (
          <Link to={target.path} className={tableLinkClassName}>
            {t(`notifications.targetKind.${target.kind}`)}{" "}
            {target.name ?? <span className="font-mono text-xs">{target.id.slice(0, 12)}</span>}
          </Link>
        );
      },
    },
    { id: "source", header: t("notifications.source"), cell: (row) => row.sourceService },
    {
      id: "read",
      header: t("notifications.read"),
      cell: (row) =>
        row.readTime ? (
          t("notifications.statusRead")
        ) : (
          <span className="inline-flex items-center gap-2">
            {t("notifications.statusUnread")}
            <Button
              size="xs"
              variant="outline"
              disabled={markAsRead.isPending}
              onClick={() => markAsRead.mutate(row.notificationId)}
            >
              {t("notifications.markAsRead")}
            </Button>
          </span>
        ),
    },
  ];

  return (
    <div className="p-8">
      <PageHeader
        title={t("notifications.title")}
        description={t("notifications.description")}
        actions={
          <Button variant="outline" disabled={markAllAsRead.isPending} onClick={() => markAllAsRead.mutate()}>
            {t("notifications.markAllAsRead")}
          </Button>
        }
      />

      <div className="mb-4 flex flex-wrap items-end gap-4">
        <div className="w-56">
          <FormField label={t("notifications.minSeverity")}>
            {(controlProps) => (
              <Select
                {...controlProps}
                value={severityParam in SEVERITY_BY_PARAM ? severityParam : ALL}
                onValueChange={(value) => setFilter("minSeverity", value === ALL ? "" : value)}
                options={[
                  { value: ALL, label: t("notifications.severityAll") },
                  { value: "info", label: t("notifications.severityInfoUp") },
                  { value: "warning", label: t("notifications.severityWarningUp") },
                  { value: "error", label: t("notifications.severityErrorOnly") },
                ]}
              />
            )}
          </FormField>
        </div>
        <label className="flex items-center gap-2 pb-2 text-sm font-medium">
          <input
            type="checkbox"
            checked={unreadOnly}
            onChange={(e) => setFilter("unread", e.target.checked ? "1" : "")}
          />
          {t("notifications.unreadOnly")}
        </label>
      </div>

      {listQuery.isError ? (
        <LoadError title={t("notifications.loadFailed")} error={listQuery.error} onRetry={() => listQuery.refetch()} />
      ) : (
        <>
          <DataTable
            columns={columns}
            data={notifications}
            getRowId={(row) => row.notificationId}
            labels={tableLabels}
            pageSize={TABLE_PAGE_SIZE}
            loading={listQuery.isPending}
            emptyState={
              <EmptyState title={t("notifications.empty")} description={t("notifications.emptyDescription")} />
            }
          />
          <CursorPager pages={pages} nextToken={listQuery.data?.nextPageToken ?? ""} />
        </>
      )}
    </div>
  );
}
