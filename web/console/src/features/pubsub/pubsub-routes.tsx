import type { ApiClients } from "@minerva/api-client";
import React from "react";
import { Route, Routes } from "react-router-dom";
import { PubSubLayout } from "./pubsub-layout";
import { SubscriptionList } from "./subscription-list";
import { TopicDetail } from "./topic-detail";
import { TopicList } from "./topic-list";

/** Routes below `/p/:project/pubsub`: Topics and Subscriptions tabs, and a topic's message page. */
export function PubSubRoutes({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  return (
    <Routes>
      <Route element={<PubSubLayout apiClients={apiClients} />}>
        <Route index element={<TopicList apiClients={apiClients} />} />
        <Route path="subscriptions" element={<SubscriptionList apiClients={apiClients} />} />
      </Route>
      <Route path="topics/:topic" element={<TopicDetail apiClients={apiClients} />} />
    </Routes>
  );
}
