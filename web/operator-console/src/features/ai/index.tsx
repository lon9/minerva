import { useAuth } from "@minerva/auth";
import React from "react";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { AiCredentialPage } from "./ai-credential-page";

export default function AiFeature(): React.ReactElement {
  const auth = useAuth();
  return <AiCredentialPage apiClients={buildOperatorApiClients(auth)} />;
}
