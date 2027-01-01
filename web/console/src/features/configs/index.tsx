import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { ServiceGate } from "../services/service-gate";
import { ConfigList } from "./config-list";

export default function ConfigsFeature(): React.ReactElement {
  const apiClients = useApiClients();

  return (
    <ServiceGate service="config" titleKey="configs.title" apiClients={apiClients}>
      <ConfigList apiClients={apiClients} />
    </ServiceGate>
  );
}
