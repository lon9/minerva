import { useAuth } from "@minerva/auth";
import { useTranslation } from "@minerva/i18n";
import { PageHeader } from "@minerva/ui";
import React from "react";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { BlocklistSection } from "./blocklist-section";
import { DomainsSection } from "./domains-section";

/**
 * Operator view of every custom domain across Projects, with force release
 * (a reason is mandatory and goes to the audit log) and the hostname
 * blocklist (routing-service-design.md 7章). Authorization is the server's
 * decision; this page only surfaces it.
 */
export default function CustomDomainsFeature(): React.ReactElement {
  const { t } = useTranslation();
  const auth = useAuth();
  const api = buildOperatorApiClients(auth).routingPlatform;

  return (
    <div className="p-8 space-y-10">
      <PageHeader
        title={t("operatorCustomDomains.title")}
        description={t("operatorCustomDomains.description")}
        className="pb-0"
      />
      <DomainsSection api={api} />
      <BlocklistSection api={api} />
    </div>
  );
}
