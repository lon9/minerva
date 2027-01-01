import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { UsagePage } from "./usage-page";

export default function UsageFeature(): React.ReactElement {
  return <UsagePage apiClients={useApiClients()} />;
}
