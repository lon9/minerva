import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { IamRoutes } from "./iam-routes";

export default function IamFeature(): React.ReactElement {
  const apiClients = useApiClients();

  return <IamRoutes apiClients={apiClients} />;
}
