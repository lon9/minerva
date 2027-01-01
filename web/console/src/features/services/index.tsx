import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { ServiceList } from "./service-list";

export default function ServicesFeature(): React.ReactElement {
  const apiClients = useApiClients();

  return <ServiceList apiClients={apiClients} />;
}
