import React from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { useFunctionContext } from "./function-context";
import { FunctionInvoke } from "./function-invoke";

export function FunctionInvokeTab(): React.ReactElement {
  const { fn, apiClients } = useFunctionContext();
  const { projectId, environmentId } = useCurrentProject();
  return (
    <FunctionInvoke
      apiClients={apiClients}
      projectId={projectId}
      environmentId={environmentId}
      functionId={fn.functionId}
      name={fn.name}
    />
  );
}
