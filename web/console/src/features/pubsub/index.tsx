import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { ServiceGate } from "../services/service-gate";
import { PubSubRoutes } from "./pubsub-routes";

export default function PubSubFeature(): React.ReactElement {
  const apiClients = useApiClients();

  return (
    <ServiceGate service="pubsub" titleKey="pubsub.title" apiClients={apiClients}>
      <PubSubRoutes apiClients={apiClients} />
    </ServiceGate>
  );
}
