import React from "react";
import { useLocation } from "react-router-dom";
import { useApiClients } from "../../lib/api-clients-context";
import { OrganizationAiSettings } from "../ai/organization-ai-settings";
import { OrganizationList } from "./organization-list";
import { OrganizationMembers } from "./organization-members";

export default function OrganizationsFeature(): React.ReactElement {
  const location = useLocation();
  const apiClients = useApiClients();

  if (location.pathname.endsWith("/members")) {
    return <OrganizationMembers apiClients={apiClients} />;
  }

  if (location.pathname.endsWith("/ai")) {
    return <OrganizationAiSettings apiClients={apiClients} />;
  }

  return <OrganizationList apiClients={apiClients} />;
}
