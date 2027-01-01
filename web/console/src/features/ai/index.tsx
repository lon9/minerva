import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { ServiceGate } from "../services/service-gate";
import { AiSettings } from "./ai-settings";

export default function AiFeature(): React.ReactElement {
  const apiClients = useApiClients();

  return (
    <ServiceGate service="ai" titleKey="ai.title" apiClients={apiClients}>
      <AiSettings apiClients={apiClients} />
    </ServiceGate>
  );
}
