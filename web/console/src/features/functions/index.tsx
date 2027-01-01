import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { ServiceGate } from "../services/service-gate";
import { FunctionRoutes } from "./function-routes";

export default function FunctionsFeature(): React.ReactElement {
  const apiClients = useApiClients();

  return (
    <ServiceGate service="function" titleKey="functions.title" apiClients={apiClients}>
      <FunctionRoutes apiClients={apiClients} />
    </ServiceGate>
  );
}
