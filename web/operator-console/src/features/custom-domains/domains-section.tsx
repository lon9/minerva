import { getErrorMessage, type OperatorApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useTableLabels } from "@minerva/shell";
import {
  Button,
  DataTable,
  type DataTableColumn,
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  EmptyState,
  FormField,
  Input,
  Select,
  StatusBadge,
  type StatusTone,
  useToast,
} from "@minerva/ui";
import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useSearchParams } from "react-router-dom";

type RoutingApi = OperatorApiClients["routingPlatform"];
type CustomDomain = Awaited<ReturnType<RoutingApi["listAllCustomDomains"]>>["customDomains"][number];

export const DOMAINS_KEY = ["routing-domains"];

// Radix Select cannot hold an empty value, so "any state" is a sentinel.
const ANY_STATE = "__any__";
// The server filters by the stored state name; each row reports the matching status.reason (ADR-0136).
const FILTER_STATES = [
  "PENDING_DNS",
  "PROVISIONING",
  "ACTIVE",
  "DNS_MISCONFIGURED",
  "FAILED",
  "EXPIRED",
  "RELEASED",
  "DELETING",
] as const;
const FILTER_REASON: Record<(typeof FILTER_STATES)[number], string> = {
  PENDING_DNS: "PendingDNS",
  PROVISIONING: "Provisioning",
  ACTIVE: "Active",
  DNS_MISCONFIGURED: "DNSMisconfigured",
  FAILED: "Failed",
  EXPIRED: "Expired",
  RELEASED: "Released",
  DELETING: "Deleting",
};
const NOT_RELEASABLE: ReadonlySet<string> = new Set(["Released", "Deleting"]);

const STATE_LABEL_KEYS: Record<string, string> = {
  PendingDNS: "operatorCustomDomains.state.pendingDns",
  Provisioning: "operatorCustomDomains.state.provisioning",
  Active: "operatorCustomDomains.state.active",
  DNSMisconfigured: "operatorCustomDomains.state.dnsMisconfigured",
  Failed: "operatorCustomDomains.state.failed",
  Expired: "operatorCustomDomains.state.expired",
  Released: "operatorCustomDomains.state.released",
  Deleting: "operatorCustomDomains.state.deleting",
};
const stateLabelKey = (reason: string): string => STATE_LABEL_KEYS[reason] ?? "operatorCustomDomains.state.unspecified";

function toneFor(reason: string): StatusTone {
  switch (reason) {
    case "Active":
      return "success";
    case "Provisioning":
      return "info";
    case "PendingDNS":
    case "DNSMisconfigured":
      return "warning";
    case "Failed":
    case "Expired":
      return "destructive";
    default:
      return "neutral";
  }
}

interface Filters {
  hostname: string;
  projectId: string;
  /** One of FILTER_STATES, or "" for any state. */
  state: string;
}

/** The state a `?state=` value names; an unknown value means any state. */
function stateFromParam(value: string): string {
  return FILTER_STATES.find((state) => state === value) ?? "";
}

/** Domains across Projects. The filters are server-side, so they apply on Search and live in the URL. */
export function DomainsSection({ api }: { api: RoutingApi }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const tableLabels = useTableLabels(t("operatorCustomDomains.filter"));
  const [params, setParams] = useSearchParams();
  const filters: Filters = {
    hostname: params.get("hostname") ?? "",
    projectId: params.get("projectId") ?? "",
    state: stateFromParam(params.get("state") ?? ""),
  };
  const [draft, setDraft] = useState<Filters>(filters);
  const [releasing, setReleasing] = useState<CustomDomain | null>(null);
  const [reason, setReason] = useState("");
  const [releaseError, setReleaseError] = useState("");

  const domainsQuery = useInfiniteQuery({
    queryKey: [...DOMAINS_KEY, filters],
    initialPageParam: "",
    queryFn: ({ pageParam }) => api.listAllCustomDomains({ ...filters, pageToken: pageParam }),
    getNextPageParam: (last) => last.nextPageToken || undefined,
    refetchOnWindowFocus: false,
  });
  const domains = domainsQuery.data?.pages.flatMap((page) => page.customDomains) ?? [];

  const releaseMutation = useMutation({
    mutationFn: async (domain: CustomDomain) => {
      await api.forceReleaseCustomDomain({ customDomainId: domain.customDomainId, reason: reason.trim() });
      return domain;
    },
    onSuccess: async (domain) => {
      setReleasing(null);
      toast({ title: t("operatorCustomDomains.released", { hostname: domain.hostname }) });
      await queryClient.invalidateQueries({ queryKey: DOMAINS_KEY });
    },
    onError: (error) => setReleaseError(getErrorMessage(error, t("operatorCustomDomains.releaseFailed"))),
  });

  const search = (): void => {
    const next = new URLSearchParams();
    if (draft.hostname.trim()) next.set("hostname", draft.hostname.trim());
    if (draft.projectId.trim()) next.set("projectId", draft.projectId.trim());
    if (draft.state !== "") next.set("state", draft.state);
    setParams(next, { replace: true });
  };

  const openRelease = (domain: CustomDomain): void => {
    setReason("");
    setReleaseError("");
    setReleasing(domain);
  };

  const columns: readonly DataTableColumn<CustomDomain>[] = [
    {
      id: "hostname",
      header: t("operatorCustomDomains.hostname"),
      sortValue: (d) => d.hostname,
      cell: (d) => <span className="font-mono text-sm">{d.hostname}</span>,
    },
    {
      id: "projectId",
      header: t("operatorCustomDomains.projectId"),
      cell: (d) => <span className="font-mono text-sm">{d.projectId}</span>,
    },
    {
      id: "target",
      header: t("operatorCustomDomains.targetId"),
      cell: (d) => <span className="font-mono text-sm">{d.target.value}</span>,
    },
    {
      id: "state",
      header: t("operatorCustomDomains.stateColumn"),
      cell: (d) => (
        <StatusBadge tone={toneFor(d.status?.reason ?? "")}>{t(stateLabelKey(d.status?.reason ?? ""))}</StatusBadge>
      ),
    },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (d) =>
        NOT_RELEASABLE.has(d.status?.reason ?? "") ? null : (
          <Button
            variant="destructive"
            size="sm"
            aria-label={t("operatorCustomDomains.forceReleaseLabel", { hostname: d.hostname })}
            onClick={() => openRelease(d)}
          >
            {t("operatorCustomDomains.forceRelease")}
          </Button>
        ),
    },
  ];

  const stateOptions = [
    { value: ANY_STATE, label: t("operatorCustomDomains.anyState") },
    ...FILTER_STATES.map((state) => ({ value: state, label: t(stateLabelKey(FILTER_REASON[state])) })),
  ];

  return (
    <section aria-label={t("operatorCustomDomains.domains")} className="space-y-4">
      <form
        className="flex flex-wrap items-end gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          search();
        }}
      >
        <div className="w-56">
          <FormField label={t("operatorCustomDomains.hostname")}>
            {(controlProps) => (
              <Input
                {...controlProps}
                value={draft.hostname}
                onChange={(e) => setDraft({ ...draft, hostname: e.target.value })}
              />
            )}
          </FormField>
        </div>
        <div className="w-56">
          <FormField label={t("operatorCustomDomains.projectId")}>
            {(controlProps) => (
              <Input
                {...controlProps}
                value={draft.projectId}
                onChange={(e) => setDraft({ ...draft, projectId: e.target.value })}
              />
            )}
          </FormField>
        </div>
        <div className="w-56">
          <FormField label={t("operatorCustomDomains.stateColumn")}>
            {(controlProps) => (
              <Select
                {...controlProps}
                options={stateOptions}
                value={draft.state === "" ? ANY_STATE : draft.state}
                onValueChange={(value) =>
                  setDraft({ ...draft, state: value === ANY_STATE ? "" : stateFromParam(value) })
                }
              />
            )}
          </FormField>
        </div>
        <Button type="submit">{t("operatorCustomDomains.search")}</Button>
      </form>

      {domainsQuery.isError ? (
        <LoadError
          title={t("operatorCustomDomains.loadFailed")}
          error={domainsQuery.error}
          onRetry={() => domainsQuery.refetch()}
        />
      ) : (
        <>
          <DataTable
            columns={columns}
            data={domains}
            getRowId={(d) => d.customDomainId}
            labels={tableLabels}
            loading={domainsQuery.isPending}
            emptyState={
              <EmptyState
                title={t("operatorCustomDomains.empty")}
                description={t("operatorCustomDomains.emptyDescription")}
              />
            }
          />
          {domainsQuery.hasNextPage ? (
            <Button
              variant="outline"
              disabled={domainsQuery.isFetchingNextPage}
              onClick={() => void domainsQuery.fetchNextPage()}
            >
              {t("operatorCustomDomains.loadMore")}
            </Button>
          ) : null}
        </>
      )}

      <Dialog open={releasing !== null} onOpenChange={(open) => !open && setReleasing(null)}>
        <DialogContent aria-describedby="release-description">
          <form
            className="grid gap-4"
            onSubmit={(e) => {
              e.preventDefault();
              if (releasing) releaseMutation.mutate(releasing);
            }}
          >
            <DialogHeader>
              <DialogTitle>
                {t("operatorCustomDomains.releaseTitle", { hostname: releasing?.hostname ?? "" })}
              </DialogTitle>
            </DialogHeader>
            <p id="release-description" className="text-sm text-muted-foreground">
              {t("operatorCustomDomains.releaseDescription", {
                hostname: releasing?.hostname ?? "",
                projectId: releasing?.projectId ?? "",
              })}
            </p>
            <FormField label={t("operatorCustomDomains.reason")}>
              {(controlProps) => <Input {...controlProps} value={reason} onChange={(e) => setReason(e.target.value)} />}
            </FormField>
            {releaseError ? (
              <p role="alert" className="text-sm text-destructive">
                {releaseError}
              </p>
            ) : null}
            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" onClick={() => setReleasing(null)}>
                {t("common.cancel")}
              </Button>
              <Button type="submit" variant="destructive" disabled={reason.trim() === "" || releaseMutation.isPending}>
                {t("operatorCustomDomains.confirmRelease")}
              </Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>
    </section>
  );
}
