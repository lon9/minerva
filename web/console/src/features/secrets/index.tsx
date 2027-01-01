import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { ServiceGate } from "../services/service-gate";
import { SecretRoutes } from "./secret-routes";

export default function SecretsFeature(): React.ReactElement {
  const apiClients = useApiClients();

  return (
    <ServiceGate service="secret" titleKey="secrets.title" apiClients={apiClients}>
      <SecretRoutes apiClients={apiClients} />
    </ServiceGate>
  );
}
