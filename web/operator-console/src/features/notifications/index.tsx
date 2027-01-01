import { useAuth } from "@minerva/auth";
import { useTranslation } from "@minerva/i18n";
import { createDestinationsApi, NotificationDestinations } from "@minerva/shell";
import { PageHeader } from "@minerva/ui";
import React from "react";
import { buildOperatorApiClients } from "../../lib/operator-api-clients";
import { SendNotificationPanel } from "./send-notification-panel";

export default function NotificationsFeature(): React.ReactElement {
  const { t } = useTranslation();
  const auth = useAuth();
  const apiClients = buildOperatorApiClients(auth);
  const destinationsApi = React.useMemo(
    () => createDestinationsApi(apiClients.notificationPlatform, ""),
    [apiClients.notificationPlatform],
  );

  return (
    <div className="p-8">
      <PageHeader title={t("operatorNotifications.title")} description={t("operatorNotifications.description")} />
      <div className="flex flex-col gap-6">
        <SendNotificationPanel apiClients={apiClients} />
        <NotificationDestinations api={destinationsApi} />
      </div>
    </div>
  );
}
