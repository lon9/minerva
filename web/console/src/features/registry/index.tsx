import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { ServiceGate } from "../services/service-gate";
import { RepositoryRoutes } from "./repository-routes";

export default function RegistryFeature(): React.ReactElement {
  const apiClients = useApiClients();

  return (
    <ServiceGate service="registry" titleKey="registry.title" apiClients={apiClients}>
      <RepositoryRoutes apiClients={apiClients} />
    </ServiceGate>
  );
}
