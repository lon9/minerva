import type { ApiClients } from "@minerva/api-client";
import React, { useMemo } from "react";
import { Route, Routes, useParams } from "react-router-dom";
import { useApiClients } from "../../lib/api-clients-context";
import { useCurrentProject } from "../../lib/current-project-context";
import { BucketObjectStore } from "../../lib/storage-s3";
import { ServiceGate } from "../services/service-gate";
import { BucketList } from "./bucket-list";
import { credentialFetcher } from "./credentials";
import { ObjectBrowser } from "./object-browser";

// BucketDetail owns one BucketObjectStore per (project, bucket): its in-memory
// credentials must not outlive a switch to another project or bucket.
function BucketDetail({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { projectId } = useCurrentProject();
  const bucketName = useParams().bucket ?? "";
  const store = useMemo(
    () => new BucketObjectStore({ fetchCredentials: credentialFetcher(apiClients, projectId, bucketName) }),
    [apiClients, projectId, bucketName],
  );
  return <ObjectBrowser bucketName={bucketName} store={store} />;
}

export default function StorageFeature(): React.ReactElement {
  const apiClients = useApiClients();

  return (
    <ServiceGate service="storage" titleKey="storage.title" apiClients={apiClients}>
      <Routes>
        <Route index element={<BucketList apiClients={apiClients} />} />
        <Route path=":bucket/*" element={<BucketDetail apiClients={apiClients} />} />
      </Routes>
    </ServiceGate>
  );
}
