import { type ApiClients, getErrorMessage, type Topic } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, Dialog, DialogContent, DialogHeader, DialogTitle, FormField, Input } from "@minerva/ui";
import { useMutation } from "@tanstack/react-query";
import React, { useState } from "react";
import { buildTopicUpdate, type TopicLimitsForm, topicLimitsForm } from "./pubsub-model";

interface TopicEditDialogProps {
  readonly apiClients: ApiClients;
  readonly projectId: string;
  /** The topic being edited; the dialog is open while this is set. */
  readonly topic: Topic | null;
  readonly onClose: () => void;
  readonly onSaved: () => void;
}

/** Edits a topic's retention and size limits; only the limits that changed are sent, with the etag that was read. */
export function TopicEditDialog({ topic, onClose, ...rest }: TopicEditDialogProps): React.ReactElement {
  return (
    <Dialog open={topic !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent aria-describedby={undefined}>
        {topic !== null && (
          <TopicEditForm key={`${topic.topicId}-${topic.etag}`} topic={topic} onClose={onClose} {...rest} />
        )}
      </DialogContent>
    </Dialog>
  );
}

function TopicEditForm({
  apiClients,
  projectId,
  topic,
  onClose,
  onSaved,
}: Omit<TopicEditDialogProps, "topic"> & { topic: Topic }): React.ReactElement {
  const { t } = useTranslation();
  const [form, setForm] = useState<TopicLimitsForm>(() => topicLimitsForm(topic));
  const [error, setError] = useState("");
  const update = buildTopicUpdate(topic, form);

  const saveMutation = useMutation({
    mutationFn: async () => {
      if (update === null) return;
      await apiClients.pubsub.updateTopic({
        projectId,
        topicId: topic.topicId,
        resource: update.resource,
        updateMask: { paths: update.paths },
      });
    },
    onSuccess: () => {
      onSaved();
      onClose();
    },
    onError: (e) => setError(getErrorMessage(e, t("pubsub.topics.edit.failed"))),
  });

  const field = (key: keyof TopicLimitsForm, label: string, inputMode: "numeric" | "decimal") => (
    <FormField label={label}>
      {(controlProps) => (
        <Input
          {...controlProps}
          value={form[key]}
          inputMode={inputMode}
          onChange={(e) => setForm({ ...form, [key]: e.target.value })}
          autoComplete="off"
        />
      )}
    </FormField>
  );

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        setError("");
        saveMutation.mutate();
      }}
      className="grid gap-4"
    >
      <DialogHeader>
        <DialogTitle>{t("pubsub.topics.edit.title", { name: topic.name })}</DialogTitle>
      </DialogHeader>
      {field("retentionDays", t("pubsub.topics.edit.retentionDays"), "decimal")}
      {field("maxBytes", t("pubsub.topics.edit.maxBytes"), "numeric")}
      {field("maxMsgBytes", t("pubsub.topics.edit.maxMsgBytes"), "numeric")}
      <p className="text-sm text-muted-foreground">{t("pubsub.topics.edit.lowerWarning")}</p>
      {error !== "" && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      <div className="flex justify-end gap-2">
        <Button type="button" variant="outline" onClick={onClose}>
          {t("common.cancel")}
        </Button>
        <Button type="submit" disabled={update === null || saveMutation.isPending}>
          {t("pubsub.topics.edit.save")}
        </Button>
      </div>
    </form>
  );
}
