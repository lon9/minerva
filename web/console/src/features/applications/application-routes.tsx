import type { ApiClients } from "@minerva/api-client";
import React from "react";
import { Route, Routes } from "react-router-dom";
import { ApplicationDetail } from "./application-detail";
import { ApplicationList } from "./application-list";
import { ApplicationLogsTab, ApplicationMetricsTab } from "./application-observability-tabs";
import { ApplicationOverview } from "./application-overview";
import { ApplicationReleasesTab } from "./application-releases-tab";
import { ApplicationSettings } from "./application-settings";

/** Routes below `/e/:env/applications`: the list, and a detail page whose tabs are child routes. */
export function ApplicationRoutes({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  return (
    <Routes>
      <Route index element={<ApplicationList apiClients={apiClients} />} />
      <Route path=":app" element={<ApplicationDetail apiClients={apiClients} />}>
        <Route index element={<ApplicationOverview />} />
        <Route path="releases" element={<ApplicationReleasesTab />} />
        <Route path="logs" element={<ApplicationLogsTab />} />
        <Route path="metrics" element={<ApplicationMetricsTab />} />
        <Route path="settings" element={<ApplicationSettings />} />
      </Route>
    </Routes>
  );
}
