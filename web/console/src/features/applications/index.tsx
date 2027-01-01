import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { ServiceGate } from "../services/service-gate";
import { ApplicationRoutes } from "./application-routes";

export default function ApplicationsFeature(): React.ReactElement {
  const apiClients = useApiClients();

  return (
    <ServiceGate service="application" titleKey="applications.title" apiClients={apiClients}>
      <ApplicationRoutes apiClients={apiClients} />
    </ServiceGate>
  );
}
