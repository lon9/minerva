import { useAuth } from "@minerva/auth";
import React from "react";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { OperatorsList } from "./operators-list";

export default function OperatorsFeature(): React.ReactElement {
  const auth = useAuth();
  return <OperatorsList apiClients={buildOperatorApiClients(auth)} />;
}
