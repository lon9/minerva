import type { ApiClients } from "@minerva/api-client";
import React from "react";
import { Route, Routes } from "react-router-dom";
import { FunctionDetail } from "./function-detail";
import { FunctionInvokeTab } from "./function-invoke-tab";
import { FunctionList } from "./function-list";
import { FunctionLogsTab } from "./function-logs-tab";
import { FunctionOverview } from "./function-overview";
import { FunctionSettings } from "./function-settings";
import { FunctionTriggersTab } from "./function-triggers-tab";
import { FunctionVersionsTab } from "./function-versions-tab";

/** Routes below `/e/:env/functions`: the list, and a detail page whose tabs are child routes. */
export function FunctionRoutes({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  return (
    <Routes>
      <Route index element={<FunctionList apiClients={apiClients} />} />
      <Route path=":fn" element={<FunctionDetail apiClients={apiClients} />}>
        <Route index element={<FunctionOverview />} />
        <Route path="versions" element={<FunctionVersionsTab />} />
        <Route path="triggers" element={<FunctionTriggersTab />} />
        <Route path="invoke" element={<FunctionInvokeTab />} />
        <Route path="logs" element={<FunctionLogsTab />} />
        <Route path="settings" element={<FunctionSettings />} />
      </Route>
    </Routes>
  );
}
