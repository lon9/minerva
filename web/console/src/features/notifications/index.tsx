import { createDestinationsApi, NotificationDestinations } from "@minerva/shell";
import React from "react";
import { useApiClients } from "../../lib/api-clients-context";
import { useCurrentProject } from "../../lib/current-project-context";
import { NotificationList } from "./notification-list";

export default function NotificationsFeature(): React.ReactElement {
  const { projectId } = useCurrentProject();

  const apiClients = useApiClients();

  const destinationsApi = React.useMemo(
    () => createDestinationsApi(apiClients.notification, projectId),
    [apiClients.notification, projectId],
  );

  return (
    <>
      <NotificationList apiClients={apiClients} />
      <div className="px-8 pb-8">
        <NotificationDestinations api={destinationsApi} />
      </div>
    </>
  );
}
