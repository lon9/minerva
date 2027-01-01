import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { ServiceGate } from "../services/service-gate";
import { JobRoutes } from "./job-routes";

export default function JobsFeature(): React.ReactElement {
  const apiClients = useApiClients();

  return (
    <ServiceGate service="application" titleKey="jobs.title" apiClients={apiClients}>
      <JobRoutes apiClients={apiClients} />
    </ServiceGate>
  );
}
