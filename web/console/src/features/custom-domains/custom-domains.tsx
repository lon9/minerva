import { type ApiClients, type CustomDomain, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button } from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { ManagedBy, managerOf } from "../../lib/managed-by";

/** The workload a domain serves. */
export type DomainTarget = { kind: "application" | "function"; id: string };

interface CustomDomainsProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  target: DomainTarget;
}

// Keyed by status.reason, which carries the domain's own state name (ADR-0136).
const STATE_LABEL_KEYS: Record<string, string> = {
  PendingDNS: "customDomains.state.pendingDns",
  Provisioning: "customDomains.state.provisioning",
  Active: "customDomains.state.active",
  DNSMisconfigured: "customDomains.state.dnsMisconfigured",
  Failed: "customDomains.state.failed",
  Expired: "customDomains.state.expired",
  Released: "customDomains.state.released",
  Deleting: "customDomains.state.deleting",
};
const stateLabelKey = (domain: CustomDomain): string =>
  STATE_LABEL_KEYS[domain.status?.reason ?? ""] ?? "customDomains.state.unknown";

// The DNS records and checks only matter while the owner still has something
// to fix; once serving (or gone) they are noise. Failed is a provisioning
// failure after DNS was verified, and the server sends no records for it.
const DNS_ACTION_STATES: ReadonlySet<string> = new Set(["PendingDNS", "DNSMisconfigured"]);

const NON_VERIFIABLE_STATES: ReadonlySet<string> = new Set(["Deleting", "Released", "Expired"]);

const fieldClass = "w-full px-3 py-2 border border-input rounded bg-background text-foreground";

function copyToClipboard(value: string): void {
  void navigator.clipboard?.writeText(value);
}

function DnsRecords({ domain }: { domain: CustomDomain }): React.ReactElement {
  const { t } = useTranslation();
  return (
    <table className="w-full border-collapse border border-input text-sm">
      <thead>
        <tr>
          <th className="border border-input p-2 text-left">{t("customDomains.records.type")}</th>
          <th className="border border-input p-2 text-left">{t("customDomains.records.name")}</th>
          <th className="border border-input p-2 text-left">{t("customDomains.records.value")}</th>
          <th className="border border-input p-2" />
        </tr>
      </thead>
      <tbody>
        {domain.dnsRecords.map((record) => (
          <tr key={`${record.type}:${record.name}`}>
            <td className="border border-input p-2">{record.type}</td>
            <td className="border border-input p-2 font-mono">{record.name}</td>
            <td className="border border-input p-2 font-mono">{record.value}</td>
            <td className="border border-input p-2">
              <Button
                variant="outline"
                size="sm"
                aria-label={t("customDomains.records.copyLabel", { type: record.type })}
                onClick={() => copyToClipboard(record.value)}
              >
                {t("customDomains.records.copy")}
              </Button>
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

interface DnsInstructionsProps {
  apiClients: ApiClients;
  projectId: string;
  domain: CustomDomain;
  queryKey: readonly unknown[];
}

// ListCustomDomains leaves the DNS records out (each costs a lookup), so a
// domain that still needs DNS changes fetches them through GetCustomDomain.
function DnsInstructions({ apiClients, projectId, domain, queryKey }: DnsInstructionsProps): React.ReactElement {
  const { t } = useTranslation();
  const { data, isError } = useQuery({
    queryKey: [...queryKey, "records", domain.customDomainId, domain.status?.reason],
    queryFn: async () => await apiClients.routing.getCustomDomain({ projectId, customDomainId: domain.customDomainId }),
  });
  return (
    <div className="mt-3">
      <p className="mb-2 text-sm">{t("customDomains.publishRecords")}</p>
      {isError && <p className="text-sm text-destructive">{t("customDomains.recordsFailed")}</p>}
      {data && <DnsRecords domain={data} />}
      <LastCheck domain={domain} />
    </div>
  );
}

function LastCheck({ domain }: { domain: CustomDomain }): React.ReactElement | null {
  const { t } = useTranslation();
  const check = domain.lastCheck;
  if (!check) {
    return null;
  }
  const checkLabel = (ok: boolean): string => t(ok ? "customDomains.checkOk" : "customDomains.checkNotFound");
  return (
    <ul className="mt-2 text-sm">
      <li>{t("customDomains.lastCheck.ownership", { result: checkLabel(check.txtOk) })}</li>
      <li>{t("customDomains.lastCheck.routing", { result: checkLabel(check.targetOk) })}</li>
      {check.caaWarning && <li className="text-destructive">{t("customDomains.lastCheck.caaWarning")}</li>}
    </ul>
  );
}

export function CustomDomains({
  apiClients,
  projectId,
  environmentId,
  target,
}: CustomDomainsProps): React.ReactElement {
  const { t } = useTranslation();
  const [hostname, setHostname] = useState("");
  const [actionError, setActionError] = useState("");
  const [deletingId, setDeletingId] = useState<string | null>(null);
  const [confirmationInput, setConfirmationInput] = useState("");
  const queryClient = useQueryClient();
  const queryKey = ["custom-domains", projectId, environmentId, target.kind, target.id];

  const { data } = useQuery({
    queryKey,
    queryFn: async () =>
      await apiClients.routing.listCustomDomains({
        projectId,
        environmentId,
        ...(target.kind === "function" ? { functionId: target.id } : { applicationId: target.id }),
      }),
  });
  const domains = data?.customDomains ?? [];

  // The limit is a hint: a Project that may not read it still gets the panel.
  const limitsKey = ["custom-domain-limits", projectId];
  const limitsQuery = useQuery({
    queryKey: limitsKey,
    queryFn: async () => await apiClients.routing.getLimits({ projectId }),
    retry: false,
  });
  const domainLimit = limitsQuery.data?.limits.find((l) => l.resource === "custom_domains");
  const refresh = async (): Promise<void> => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey }),
      queryClient.invalidateQueries({ queryKey: limitsKey }),
    ]);
  };
  const handleError =
    (fallback: string) =>
    (error: unknown): void => {
      setActionError(getErrorMessage(error, fallback));
    };

  const createMutation = useMutation({
    mutationFn: async () => {
      setActionError("");
      return await apiClients.routing.createCustomDomain({
        projectId,
        environmentId,
        target:
          target.kind === "function"
            ? { case: "functionId", value: target.id }
            : { case: "applicationId", value: target.id },
        hostname,
      });
    },
    onSuccess: async () => {
      setHostname("");
      await refresh();
    },
    onError: handleError(t("customDomains.addFailed")),
  });

  const verifyMutation = useMutation({
    mutationFn: async (domainId: string) => {
      setActionError("");
      return await apiClients.routing.verifyCustomDomain({ projectId, customDomainId: domainId });
    },
    onSuccess: refresh,
    onError: handleError(t("customDomains.verifyFailed")),
  });

  const deleteMutation = useMutation({
    mutationFn: async (domainId: string) => {
      setActionError("");
      return await apiClients.routing.deleteCustomDomain({ projectId, customDomainId: domainId });
    },
    onSuccess: async () => {
      setDeletingId(null);
      setConfirmationInput("");
      await refresh();
    },
    onError: handleError(t("customDomains.deleteFailed")),
  });

  const isBusy = createMutation.isPending || verifyMutation.isPending || deleteMutation.isPending;

  return (
    <div>
      {actionError && <div className="mb-3 text-destructive">{actionError}</div>}
      {domainLimit && (
        <p className="mb-3 text-sm text-muted-foreground">
          {t("customDomains.limit", { used: domainLimit.used, limit: domainLimit.limit })}
        </p>
      )}

      <form
        className="mb-4 flex items-end gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          createMutation.mutate();
        }}
      >
        <div className="flex-1">
          <label htmlFor={`hostname-${target.id}`} className="block text-sm font-medium">
            {t("customDomains.hostname")}
          </label>
          <input
            id={`hostname-${target.id}`}
            type="text"
            placeholder="www.example.com"
            value={hostname}
            onChange={(e) => setHostname(e.target.value)}
            className={fieldClass}
          />
        </div>
        <Button type="submit" disabled={isBusy || hostname.trim() === ""}>
          {t("customDomains.add")}
        </Button>
      </form>

      {data && domains.length === 0 && (
        <div className="py-4 text-center text-muted-foreground">{t("customDomains.empty")}</div>
      )}

      {domains.map((domain) => (
        <div key={domain.customDomainId} className="mb-4 border border-input rounded p-3">
          <div className="flex items-center justify-between gap-2">
            <div>
              <span className="font-mono font-medium">{domain.hostname}</span>
              <span className="ml-3 text-sm">{t(stateLabelKey(domain))}</span>
              {managerOf(domain.labels) !== undefined && (
                <span className="ml-3 text-sm text-muted-foreground">
                  {t("common.managedBy")}: <ManagedBy labels={domain.labels} />
                </span>
              )}
            </div>
            <div className="flex gap-2">
              {!NON_VERIFIABLE_STATES.has(domain.status?.reason ?? "") && (
                <Button
                  variant="outline"
                  size="sm"
                  disabled={isBusy}
                  onClick={() => verifyMutation.mutate(domain.customDomainId)}
                >
                  {t("customDomains.checkDnsNow")}
                </Button>
              )}
              <Button
                variant="destructive"
                size="sm"
                disabled={isBusy}
                onClick={() => {
                  setDeletingId(domain.customDomainId);
                  setConfirmationInput("");
                }}
              >
                {t("customDomains.delete")}
              </Button>
            </div>
          </div>

          {domain.status?.message && <p className="mt-2 text-sm text-destructive">{domain.status.message}</p>}

          {DNS_ACTION_STATES.has(domain.status?.reason ?? "") && (
            <DnsInstructions apiClients={apiClients} projectId={projectId} domain={domain} queryKey={queryKey} />
          )}

          {deletingId === domain.customDomainId && (
            <div className="mt-3 border border-destructive bg-destructive/10 p-3">
              <p className="mb-2 text-sm">{t("customDomains.deleteWarning", { hostname: domain.hostname })}</p>
              <label htmlFor={`delete-${domain.customDomainId}`} className="block text-sm font-medium">
                {t("customDomains.typeToConfirm", { hostname: domain.hostname })}
              </label>
              <input
                id={`delete-${domain.customDomainId}`}
                type="text"
                value={confirmationInput}
                onChange={(e) => setConfirmationInput(e.target.value)}
                className={`mt-1 mb-2 max-w-md ${fieldClass}`}
              />
              <div className="flex gap-2">
                <Button
                  variant="destructive"
                  size="sm"
                  disabled={confirmationInput !== domain.hostname || isBusy}
                  onClick={() => deleteMutation.mutate(domain.customDomainId)}
                >
                  {t("customDomains.confirmDelete")}
                </Button>
                <Button variant="outline" size="sm" onClick={() => setDeletingId(null)}>
                  {t("customDomains.cancel")}
                </Button>
              </div>
            </div>
          )}
        </div>
      ))}
    </div>
  );
}
