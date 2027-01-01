import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { AuditEventList } from "./audit-event-list";

export default function AuditFeature(): React.ReactElement {
  const apiClients = useApiClients();

  return <AuditEventList apiClients={apiClients} />;
}
