import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { ServiceGate } from "../services/service-gate";
import { WorkspaceList } from "./workspace-list";

export default function WorkspacesFeature(): React.ReactElement {
  const apiClients = useApiClients();

  return (
    <ServiceGate service="workspace" titleKey="workspaces.title" apiClients={apiClients}>
      <WorkspaceList apiClients={apiClients} />
    </ServiceGate>
  );
}
