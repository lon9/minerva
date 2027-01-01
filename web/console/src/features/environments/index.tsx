import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { EnvironmentList } from "./environment-list";

export default function EnvironmentsFeature(): React.ReactElement {
  const apiClients = useApiClients();

  return <EnvironmentList apiClients={apiClients} />;
}
