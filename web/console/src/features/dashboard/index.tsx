import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { ProjectDashboard } from "./project-dashboard";

export default function DashboardFeature(): React.ReactElement {
  return <ProjectDashboard apiClients={useApiClients()} />;
}
