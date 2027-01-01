import { useAuth } from "@minerva/auth";
import React from "react";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { AccessRequestQueue } from "./access-request-queue";

export default function AccessRequestFeature(): React.ReactElement {
  const auth = useAuth();
  const apiClients = buildOperatorApiClients(auth);

  return <AccessRequestQueue apiClients={apiClients} />;
}
