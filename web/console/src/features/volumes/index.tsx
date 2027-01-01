import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { VolumeList } from "./volume-list";

// Volumes are served by the Application Service, which is not opt-in, so there is no ServiceGate.
export default function VolumesFeature(): React.ReactElement {
  return <VolumeList apiClients={useApiClients()} />;
}
