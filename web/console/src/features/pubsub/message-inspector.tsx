import {
  type ApiClients,
  getErrorMessage,
  type PeekMessagesResponse,
  type Subscription,
  type Topic,
} from "@minerva/api-client";
import { currentLocale, formatDateTime, useTranslation } from "@minerva/i18n";
import { useTableLabels } from "@minerva/shell";
import {
  Button,
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  DataTable,
  type DataTableColumn,
  EmptyState,
  FormField,
  Select,
  Textarea,
  useToast,
} from "@minerva/ui";
import { useMutation } from "@tanstack/react-query";
import React, { useState } from "react";

interface MessageInspectorProps {
  apiClients: ApiClients;
  projectId: string;
  topic: Topic;
  subscriptions: readonly Subscription[];
}

type PeekedMessage = PeekMessagesResponse["messages"][number];

const PEEK_LIMIT = 20;
const MS_PER_SECOND = 1000;
const HEADER_SEPARATORS = [":", "="];
// Radix Select cannot hold an empty value, so "the topic itself" is a sentinel.
const VIEW_AS_TOPIC = "__topic__";

class InvalidHeaderError extends Error {
  constructor(readonly line: string) {
    super(line);
  }
}

// parseHeaders reads one "name: value" (or "name=value") per line. It throws
// InvalidHeaderError for a line with no name, so the API is never called with it.
function parseHeaders(text: string): Record<string, string> {
  const headers: Record<string, string> = {};
  for (const line of text.split("\n")) {
    const trimmed = line.trim();
    if (trimmed === "") continue;
    const at = Math.min(...HEADER_SEPARATORS.map((sep) => trimmed.indexOf(sep)).filter((index) => index > 0), Infinity);
    if (at === Infinity) throw new InvalidHeaderError(trimmed);
    headers[trimmed.slice(0, at).trim()] = trimmed.slice(at + 1).trim();
  }
  return headers;
}

function formatHeaders(headers: Record<string, string>): string {
  return Object.entries(headers)
    .map(([name, value]) => `${name}: ${value}`)
    .join(", ");
}

function formatTime(seconds: bigint | undefined): string {
  return seconds === undefined ? "" : formatDateTime(Number(seconds) * MS_PER_SECOND, currentLocale());
}

const decoder = new TextDecoder();

export function MessageInspector({
  apiClients,
  projectId,
  topic,
  subscriptions,
}: MessageInspectorProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const [payload, setPayload] = useState("");
  const [headersText, setHeadersText] = useState("");
  const [publishError, setPublishError] = useState("");
  const [viewAs, setViewAs] = useState(VIEW_AS_TOPIC);
  const [peeked, setPeeked] = useState<PeekMessagesResponse | undefined>(undefined);
  const tableLabels = useTableLabels(t("pubsub.messages.filter"));

  const topicSubscriptions = subscriptions.filter((subscription) => subscription.topicId === topic.topicId);
  const viewAsOptions = [
    { value: VIEW_AS_TOPIC, label: t("pubsub.messages.viewAsTopic") },
    ...topicSubscriptions.map((subscription) => ({ value: subscription.subscriptionId, label: subscription.name })),
  ];

  const publishMutation = useMutation({
    mutationFn: async () =>
      await apiClients.pubsub.publishMessage({
        projectId,
        topicId: topic.topicId,
        data: new TextEncoder().encode(payload),
        headers: parseHeaders(headersText),
      }),
    onSuccess: (response) => {
      setPublishError("");
      toast({ title: t("pubsub.messages.published", { sequence: response.sequence.toString() }) });
    },
    onError: (error) =>
      setPublishError(
        error instanceof InvalidHeaderError
          ? t("pubsub.messages.invalidHeader", { line: error.line })
          : getErrorMessage(error, t("pubsub.messages.publishFailed")),
      ),
  });

  const peekMutation = useMutation({
    mutationFn: async () =>
      await apiClients.pubsub.peekMessages({
        projectId,
        topicId: topic.topicId,
        subscriptionId: viewAs === VIEW_AS_TOPIC ? "" : viewAs,
        limit: PEEK_LIMIT,
      }),
    onSuccess: setPeeked,
    onError: (error) =>
      toast({ title: getErrorMessage(error, t("pubsub.messages.loadFailed")), variant: "destructive" }),
  });

  const columns: readonly DataTableColumn<PeekedMessage>[] = [
    {
      id: "sequence",
      header: t("pubsub.messages.columns.sequence"),
      sortValue: (row) => Number(row.sequence),
      cell: (row) => row.sequence.toString(),
    },
    {
      id: "published",
      header: t("pubsub.messages.columns.published"),
      cell: (row) => formatTime(row.publishTime?.seconds),
    },
    { id: "headers", header: t("pubsub.messages.columns.headers"), cell: (row) => formatHeaders(row.headers) },
    {
      id: "data",
      header: t("pubsub.messages.columns.data"),
      cell: (row) => <span className="whitespace-pre-wrap break-all font-mono">{decoder.decode(row.data)}</span>,
    },
  ];

  return (
    <div className="grid gap-6">
      <Card>
        <CardHeader>
          <CardTitle>{t("pubsub.messages.publishTitle")}</CardTitle>
        </CardHeader>
        <CardContent>
          <form
            className="grid gap-4"
            onSubmit={(e) => {
              e.preventDefault();
              setPublishError("");
              publishMutation.mutate();
            }}
          >
            <FormField label={t("pubsub.messages.payload")}>
              {(controlProps) => (
                <Textarea
                  {...controlProps}
                  className="font-mono"
                  rows={3}
                  value={payload}
                  onChange={(e) => setPayload(e.target.value)}
                />
              )}
            </FormField>
            <FormField label={t("pubsub.messages.headers")} error={publishError}>
              {(controlProps) => (
                <Textarea
                  {...controlProps}
                  className="font-mono"
                  rows={2}
                  value={headersText}
                  onChange={(e) => setHeadersText(e.target.value)}
                />
              )}
            </FormField>
            <div>
              <Button type="submit" disabled={publishMutation.isPending || payload === ""}>
                {t("pubsub.messages.publish")}
              </Button>
            </div>
          </form>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t("pubsub.messages.peekTitle")}</CardTitle>
        </CardHeader>
        <CardContent className="grid gap-4">
          <div className="flex flex-wrap items-end gap-2">
            <div className="w-64">
              <FormField label={t("pubsub.messages.viewAs")}>
                {(controlProps) => (
                  <Select {...controlProps} options={viewAsOptions} value={viewAs} onValueChange={setViewAs} />
                )}
              </FormField>
            </div>
            <Button type="button" disabled={peekMutation.isPending} onClick={() => peekMutation.mutate()}>
              {t("pubsub.messages.load")}
            </Button>
          </div>
          {peeked && viewAs !== VIEW_AS_TOPIC && (
            <p className="text-sm text-muted-foreground">
              {t("pubsub.messages.ackFloor", { sequence: peeked.ackFloorSequence.toString() })}
            </p>
          )}
          {peeked && (
            <DataTable
              columns={columns}
              data={peeked.messages}
              getRowId={(row) => row.sequence.toString()}
              labels={tableLabels}
              filterText={(row) => decoder.decode(row.data)}
              emptyState={<EmptyState title={t("pubsub.messages.empty")} />}
            />
          )}
        </CardContent>
      </Card>
    </div>
  );
}
