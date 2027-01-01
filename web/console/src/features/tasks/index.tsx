import React from "react";
import { useParams } from "react-router-dom";
import { useApiClients } from "../../lib/api-clients-context";
import { TaskDetail } from "./task-detail";
import { TaskList } from "./task-list";

export default function TasksFeature(): React.ReactElement {
  const { taskId } = useParams();
  const apiClients = useApiClients();

  return taskId ? <TaskDetail apiClients={apiClients} taskId={taskId} /> : <TaskList apiClients={apiClients} />;
}
