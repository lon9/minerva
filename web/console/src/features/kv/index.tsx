import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { ServiceGate } from "../services/service-gate";
import { KVRoutes } from "./kv-routes";

export default function KVFeature(): React.ReactElement {
  const apiClients = useApiClients();

  return (
    <ServiceGate service="kv" titleKey="kv.title" apiClients={apiClients}>
      <KVRoutes apiClients={apiClients} />
    </ServiceGate>
  );
}
