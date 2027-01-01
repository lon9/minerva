import type { ApiClients } from "@minerva/api-client";
import React from "react";
import { Route, Routes } from "react-router-dom";
import { JobDetail } from "./job-detail";
import { JobList } from "./job-list";
import { JobLogsTab } from "./job-logs-tab";
import { JobOverview } from "./job-overview";
import { JobRunsTab } from "./job-runs-tab";
import { JobSettings } from "./job-settings";

/** Routes below `/e/:env/jobs`: the list, and a detail page whose tabs are child routes. */
export function JobRoutes({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  return (
    <Routes>
      <Route index element={<JobList apiClients={apiClients} />} />
      <Route path=":job" element={<JobDetail apiClients={apiClients} />}>
        <Route index element={<JobOverview />} />
        <Route path="runs" element={<JobRunsTab />} />
        <Route path="logs" element={<JobLogsTab />} />
        <Route path="settings" element={<JobSettings />} />
      </Route>
    </Routes>
  );
}
