import type { ApiClients } from "@minerva/api-client";
import React from "react";
import { Route, Routes } from "react-router-dom";
import { KVConnection } from "./kv-connection";
import { KVDetail } from "./kv-detail";
import { KVList } from "./kv-list";
import { KVOverview } from "./kv-overview";
import { KVSettings } from "./kv-settings";

/** Routes below `/e/:env/kv`: the list, and a detail page whose tabs are child routes. */
export function KVRoutes({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  return (
    <Routes>
      <Route index element={<KVList apiClients={apiClients} />} />
      <Route path=":kv" element={<KVDetail apiClients={apiClients} />}>
        <Route index element={<KVOverview />} />
        <Route path="connection" element={<KVConnection />} />
        <Route path="settings" element={<KVSettings />} />
      </Route>
    </Routes>
  );
}
