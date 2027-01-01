import React from "react";
import { useLocation } from "react-router-dom";
import { useApiClients } from "../../lib/api-clients-context";
import { ServiceGate } from "../services/service-gate";
import { GitCredentialList } from "./git-credential-list";
import { GitHubAppCallback } from "./github-app-callback";

/** Where GitHub redirects after the App is installed (the App's Setup URL). */
export const GITHUB_APP_CALLBACK_PATH = "/github-app/callback";

export default function GitCredentialsFeature(): React.ReactElement {
  const { pathname } = useLocation();

  const apiClients = useApiClients();

  return (
    <ServiceGate service="application" titleKey="gitCredentials.title" apiClients={apiClients}>
      {pathname === GITHUB_APP_CALLBACK_PATH ? (
        <GitHubAppCallback apiClients={apiClients} />
      ) : (
        <GitCredentialList apiClients={apiClients} />
      )}
    </ServiceGate>
  );
}
