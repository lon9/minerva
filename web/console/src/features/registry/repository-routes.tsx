import type { ApiClients } from "@minerva/api-client";
import React from "react";
import { Route, Routes } from "react-router-dom";
import { RepositoryDetail } from "./repository-detail";
import { RepositoryList } from "./repository-list";

/** Routes below `/p/:project/registry`: the list, and a repository's tags (the name may contain slashes). */
export function RepositoryRoutes({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  return (
    <Routes>
      <Route index element={<RepositoryList apiClients={apiClients} />} />
      <Route path="*" element={<RepositoryDetail apiClients={apiClients} />} />
    </Routes>
  );
}
