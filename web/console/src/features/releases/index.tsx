import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { ServiceGate } from "../services/service-gate";
import { ReleaseList } from "./release-list";

export default function ReleasesFeature(): React.ReactElement {
  const apiClients = useApiClients();

  return (
    <ServiceGate service="release" titleKey="releases.title" apiClients={apiClients}>
      <ReleaseList apiClients={apiClients} />
    </ServiceGate>
  );
}
