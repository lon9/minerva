import type { ApiClients } from "@minerva/api-client";
import React, { lazy } from "react";
import { Navigate, Route, Routes } from "react-router-dom";
import { AccessRequestList } from "./access-requests";
import { GroupDetail } from "./group-detail";
import { GroupList } from "./groups";
import { RoleBindingList } from "./role-bindings";
import { RoleList } from "./roles";
import { ServiceAccountDetail } from "./service-account-detail";
import { ServiceAccountList } from "./service-accounts";

// React Flow is large and only the graph needs it, so keep it out of the IAM chunk.
const IamGraph = lazy(() => import("./graph/iam-graph").then((m) => ({ default: m.IamGraph })));

/** Routes below `/p/:project/iam`. */
export function IamRoutes({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  return (
    <Routes>
      <Route index element={<Navigate to="service-accounts" replace />} />
      <Route path="access-requests" element={<AccessRequestList apiClients={apiClients} />} />
      <Route path="service-accounts" element={<ServiceAccountList apiClients={apiClients} />} />
      <Route path="service-accounts/:serviceAccount" element={<ServiceAccountDetail apiClients={apiClients} />} />
      <Route path="groups" element={<GroupList apiClients={apiClients} />} />
      <Route path="groups/:group" element={<GroupDetail apiClients={apiClients} />} />
      <Route path="roles" element={<RoleList apiClients={apiClients} />} />
      <Route path="role-bindings" element={<RoleBindingList apiClients={apiClients} />} />
      <Route path="graph" element={<IamGraph apiClients={apiClients} />} />
    </Routes>
  );
}
