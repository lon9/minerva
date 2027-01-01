import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { ServiceGate } from "../services/service-gate";
import { BuildList } from "./build-list";

export default function BuildsFeature(): React.ReactElement {
  const apiClients = useApiClients();

  return (
    <ServiceGate service="build" titleKey="builds.title" apiClients={apiClients}>
      <BuildList apiClients={apiClients} />
    </ServiceGate>
  );
}
