import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { ServiceGate } from "../services/service-gate";
import { DatabaseRoutes } from "./database-routes";

export default function DatabasesFeature(): React.ReactElement {
  const apiClients = useApiClients();

  return (
    <ServiceGate service="database" titleKey="databases.title" apiClients={apiClients}>
      <DatabaseRoutes apiClients={apiClients} />
    </ServiceGate>
  );
}
