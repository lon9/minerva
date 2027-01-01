import { type ApiClients, getErrorMessage, type Subscription } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, Dialog, DialogContent, DialogHeader, DialogTitle, FormField, Input } from "@minerva/ui";
import { useMutation } from "@tanstack/react-query";
import React, { useState } from "react";
import { buildSubscriptionUpdate, type SubscriptionLimitsForm, subscriptionLimitsForm } from "./pubsub-model";

interface SubscriptionEditDialogProps {
  readonly apiClients: ApiClients;
  readonly projectId: string;
  /** The subscription being edited; the dialog is open while this is set. */
  readonly subscription: Subscription | null;
  readonly onClose: () => void;
  readonly onSaved: () => void;
}

/** Edits a subscription's delivery settings; its topic and start position are fixed. */
export function SubscriptionEditDialog({
  subscription,
  onClose,
  ...rest
}: SubscriptionEditDialogProps): React.ReactElement {
  return (
    <Dialog open={subscription !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent aria-describedby={undefined}>
        {subscription !== null && (
          <SubscriptionEditForm
            key={`${subscription.subscriptionId}-${subscription.etag}`}
            subscription={subscription}
            onClose={onClose}
            {...rest}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

function SubscriptionEditForm({
  apiClients,
  projectId,
  subscription,
  onClose,
  onSaved,
}: Omit<SubscriptionEditDialogProps, "subscription"> & { subscription: Subscription }): React.ReactElement {
  const { t } = useTranslation();
  const [form, setForm] = useState<SubscriptionLimitsForm>(() => subscriptionLimitsForm(subscription));
  const [error, setError] = useState("");
  const update = buildSubscriptionUpdate(subscription, form);

  const saveMutation = useMutation({
    mutationFn: async () => {
      if (update === null) return;
      await apiClients.pubsub.updateSubscription({
        projectId,
        subscriptionId: subscription.subscriptionId,
        resource: update.resource,
        updateMask: { paths: update.paths },
      });
    },
    onSuccess: () => {
      onSaved();
      onClose();
    },
    onError: (e) => setError(getErrorMessage(e, t("pubsub.subscriptions.edit.failed"))),
  });

  const field = (key: keyof SubscriptionLimitsForm, label: string) => (
    <FormField label={label}>
      {(controlProps) => (
        <Input
          {...controlProps}
          value={form[key]}
          inputMode="numeric"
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
        <DialogTitle>{t("pubsub.subscriptions.edit.title", { name: subscription.name })}</DialogTitle>
      </DialogHeader>
      {field("ackWaitSeconds", t("pubsub.subscriptions.edit.ackWaitSeconds"))}
      {field("maxDeliver", t("pubsub.subscriptions.edit.maxDeliver"))}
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
          {t("pubsub.subscriptions.edit.save")}
        </Button>
      </div>
    </form>
  );
}
