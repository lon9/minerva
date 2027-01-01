import type { ApiClients } from "@minerva/api-client";
import React from "react";
import { Route, Routes } from "react-router-dom";
import { DatabaseBackups } from "./database-backups";
import { DatabaseConnection } from "./database-connection";
import { DatabaseDetail } from "./database-detail";
import { DatabaseList } from "./database-list";
import { DatabaseOverview } from "./database-overview";
import { DatabaseSettings } from "./database-settings";
import { DatabaseUsage } from "./database-usage";

/** Routes below `/e/:env/databases`: the list, and a detail page whose tabs are child routes. */
export function DatabaseRoutes({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  return (
    <Routes>
      <Route index element={<DatabaseList apiClients={apiClients} />} />
      <Route path=":db" element={<DatabaseDetail apiClients={apiClients} />}>
        <Route index element={<DatabaseOverview />} />
        <Route path="backups" element={<DatabaseBackups />} />
        <Route path="connection" element={<DatabaseConnection />} />
        <Route path="usage" element={<DatabaseUsage />} />
        <Route path="settings" element={<DatabaseSettings />} />
      </Route>
    </Routes>
  );
}
