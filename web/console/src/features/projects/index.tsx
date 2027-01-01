import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { ProjectList } from "./project-list";

export default function ProjectsFeature(): React.ReactElement {
  const apiClients = useApiClients();

  return <ProjectList apiClients={apiClients} />;
}
