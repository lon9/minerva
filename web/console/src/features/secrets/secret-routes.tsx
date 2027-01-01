import type { ApiClients } from "@minerva/api-client";
import React from "react";
import { Route, Routes } from "react-router-dom";
import { SecretDetail } from "./secret-detail";
import { SecretList } from "./secret-list";

/** Routes below `/p/:project/secrets`: the list and one secret with its versions. */
export function SecretRoutes({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  return (
    <Routes>
      <Route index element={<SecretList apiClients={apiClients} />} />
      <Route path=":secret" element={<SecretDetail apiClients={apiClients} />} />
    </Routes>
  );
}
