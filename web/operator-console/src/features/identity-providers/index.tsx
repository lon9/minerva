import { useAuth } from "@minerva/auth";
import React from "react";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { IdentityProvidersList } from "./identity-providers-list";

export default function IdentityProvidersFeature(): React.ReactElement {
  const auth = useAuth();
  return <IdentityProvidersList apiClients={buildOperatorApiClients(auth)} />;
}
