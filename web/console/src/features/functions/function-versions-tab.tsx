import React from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { useFunctionContext } from "./function-context";
import { FunctionVersions } from "./function-versions";

export function FunctionVersionsTab(): React.ReactElement {
  const { fn, apiClients } = useFunctionContext();
  const { projectId, environmentId } = useCurrentProject();
  return (
    <FunctionVersions
      apiClients={apiClients}
      projectId={projectId}
      environmentId={environmentId}
      functionId={fn.functionId}
      name={fn.name}
      activeVersionRef={fn.activeVersionRef}
    />
  );
}
