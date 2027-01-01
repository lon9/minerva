import { useAuth } from "@minerva/auth";
import React from "react";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { TrustedSystemServicesList } from "./trusted-system-services-list";

export default function TrustedSystemServicesFeature(): React.ReactElement {
  const auth = useAuth();
  return <TrustedSystemServicesList apiClients={buildOperatorApiClients(auth)} />;
}
