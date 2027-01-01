import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { McpClientList } from "./mcp-clients";

export default function AccountFeature(): React.ReactElement {
  return <McpClientList apiClients={useApiClients()} />;
}
