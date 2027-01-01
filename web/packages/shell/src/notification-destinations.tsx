import { type Destination, DestinationChannel, getErrorMessage, Severity } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import {
  Button,
  ConfirmDialog,
  EmptyState,
  FormDialog,
  FormField,
  Input,
  Skeleton,
  StatusBadge,
  Switch,
  useToast,
} from "@minerva/ui";
import React, { useCallback, useEffect, useRef, useState } from "react";
import { LoadError } from "./load-error";

export interface NewDestination {
  channel: DestinationChannel;
  name: string;
  webhookUrl: string;
  eventTypePrefixes: string[];
  minSeverity: Severity;
}

/** What an update needs from the listed destination: which one, and the etag read with it. */
type UpdateTarget = Pick<Destination, "destinationId" | "etag">;

/**
 * What the panel needs from a console. The Operator Console binds it to
 * NotificationPlatformAdminService (PLATFORM destinations); the Console binds
 * it to NotificationService with a project_id (PROJECT destinations). The
 * Webhook URL only ever flows in: no method returns it (ADR-0135).
 */
export interface DestinationsApi {
  list(): Promise<Destination[]>;
  create(input: NewDestination): Promise<void>;
  setEnabled(destination: UpdateTarget, enabled: boolean): Promise<void>;
  replaceWebhookUrl(destination: UpdateTarget, webhookUrl: string): Promise<void>;
  remove(destinationId: string): Promise<void>;
  test(destinationId: string): Promise<{ delivered: boolean; httpStatus: number }>;
}

const CHANNELS: { value: DestinationChannel; labelKey: string }[] = [
  { value: DestinationChannel.SLACK, labelKey: "notificationDestinations.channel.slack" },
  { value: DestinationChannel.DISCORD, labelKey: "notificationDestinations.channel.discord" },
];

// INFO means "everything", so it is the first and default choice.
const SEVERITIES: { value: Severity; labelKey: string }[] = [
  { value: Severity.INFO, labelKey: "notificationDestinations.severity.info" },
  { value: Severity.WARNING, labelKey: "notificationDestinations.severity.warning" },
  { value: Severity.ERROR, labelKey: "notificationDestinations.severity.error" },
];

function severityKey(severity: Severity): string {
  return (SEVERITIES.find((option) => option.value === severity) ?? SEVERITIES[0]!).labelKey;
}

function parsePrefixes(text: string): string[] {
  return text
    .split(/[\s,]+/)
    .map((prefix) => prefix.trim())
    .filter((prefix) => prefix !== "");
}

function RadioGroup<V extends number>({
  legend,
  name,
  options,
  value,
  onChange,
}: {
  legend: string;
  name: string;
  options: { value: V; label: string }[];
  value: V;
  onChange: (value: V) => void;
}): React.ReactElement {
  return (
    <fieldset className="flex flex-col gap-2">
      <legend className="mb-1 text-sm font-medium">{legend}</legend>
      {options.map((option) => (
        <label key={option.value} className="flex items-center gap-2 text-sm">
          <input type="radio" name={name} checked={value === option.value} onChange={() => onChange(option.value)} />
          {option.label}
        </label>
      ))}
    </fieldset>
  );
}

function AddDestinationDialog({
  open,
  onOpenChange,
  onCreate,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreate: (input: NewDestination) => Promise<void>;
}): React.ReactElement {
  const { t } = useTranslation();
  const [channel, setChannel] = useState(DestinationChannel.SLACK);
  const [name, setName] = useState("");
  const [webhookUrl, setWebhookUrl] = useState("");
  const [prefixes, setPrefixes] = useState("");
  const [minSeverity, setMinSeverity] = useState(Severity.INFO);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    if (!open) return;
    setChannel(DestinationChannel.SLACK);
    setName("");
    setWebhookUrl("");
    setPrefixes("");
    setMinSeverity(Severity.INFO);
    setError("");
  }, [open]);

  const submit = async (): Promise<void> => {
    setPending(true);
    setError("");
    try {
      await onCreate({
        channel,
        name: name.trim(),
        webhookUrl: webhookUrl.trim(),
        eventTypePrefixes: parsePrefixes(prefixes),
        minSeverity,
      });
      onOpenChange(false);
    } catch (err) {
      setError(getErrorMessage(err, t("notificationDestinations.createFailed")));
    } finally {
      setPending(false);
    }
  };

  return (
    <FormDialog
      open={open}
      onOpenChange={onOpenChange}
      title={t("notificationDestinations.add")}
      description={t("notificationDestinations.addDescription")}
      error={error}
      onSubmit={() => void submit()}
      submitLabel={t("notificationDestinations.create")}
      cancelLabel={t("common.cancel")}
      closeLabel={t("common.close")}
      pending={pending}
      submitDisabled={name.trim() === "" || webhookUrl.trim() === ""}
    >
      <RadioGroup
        legend={t("notificationDestinations.channelLabel")}
        name="destination-channel"
        options={CHANNELS.map((option) => ({ value: option.value, label: t(option.labelKey) }))}
        value={channel}
        onChange={setChannel}
      />
      <FormField label={t("notificationDestinations.name")} required>
        {(props) => <Input {...props} value={name} onChange={(event) => setName(event.target.value)} />}
      </FormField>
      <FormField
        label={t("notificationDestinations.webhookUrl")}
        hint={t("notificationDestinations.webhookUrlHint")}
        required
      >
        {(props) => (
          <Input
            {...props}
            type="password"
            autoComplete="off"
            value={webhookUrl}
            onChange={(event) => setWebhookUrl(event.target.value)}
          />
        )}
      </FormField>
      <FormField label={t("notificationDestinations.prefixes")} hint={t("notificationDestinations.prefixesHint")}>
        {(props) => <Input {...props} value={prefixes} onChange={(event) => setPrefixes(event.target.value)} />}
      </FormField>
      <RadioGroup
        legend={t("notificationDestinations.minSeverity")}
        name="destination-severity"
        options={SEVERITIES.map((option) => ({ value: option.value, label: t(option.labelKey) }))}
        value={minSeverity}
        onChange={setMinSeverity}
      />
    </FormDialog>
  );
}

function ReplaceUrlDialog({
  target,
  onClose,
  onReplace,
}: {
  target: Destination | null;
  onClose: () => void;
  onReplace: (webhookUrl: string) => Promise<void>;
}): React.ReactElement {
  const { t } = useTranslation();
  const [webhookUrl, setWebhookUrl] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");

  const submit = async (): Promise<void> => {
    if (!target) return;
    setPending(true);
    setError("");
    try {
      await onReplace(webhookUrl.trim());
      onClose();
    } catch (err) {
      setError(getErrorMessage(err, t("notificationDestinations.replaceFailed")));
    } finally {
      setPending(false);
    }
  };

  return (
    <FormDialog
      open={target !== null}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={t("notificationDestinations.replaceTitle", { name: target?.name ?? "" })}
      description={t("notificationDestinations.replaceDescription")}
      error={error}
      onSubmit={() => void submit()}
      submitLabel={t("notificationDestinations.replace")}
      cancelLabel={t("common.cancel")}
      closeLabel={t("common.close")}
      pending={pending}
      submitDisabled={webhookUrl.trim() === ""}
    >
      <FormField
        label={t("notificationDestinations.newWebhookUrl")}
        hint={t("notificationDestinations.webhookUrlHint")}
        required
      >
        {(props) => (
          <Input
            {...props}
            type="password"
            autoComplete="off"
            value={webhookUrl}
            onChange={(event) => setWebhookUrl(event.target.value)}
          />
        )}
      </FormField>
    </FormDialog>
  );
}

/**
 * Slack / Discord destinations (ADR-0135 Phase 4). The Webhook URL is a
 * write-only secret: the form takes it, the list only ever shows the host and
 * a short fingerprint so two Webhooks can be told apart.
 */
export function NotificationDestinations({ api }: { api: DestinationsApi }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const [destinations, setDestinations] = useState<Destination[] | null>(null);
  const [loadError, setLoadError] = useState<unknown>(null);
  const [adding, setAdding] = useState(false);
  const [replacing, setReplacing] = useState<Destination | null>(null);
  const [deleting, setDeleting] = useState<Destination | null>(null);
  const [deletePending, setDeletePending] = useState(false);

  // Consoles rebuild their API clients on every render. Reading the latest api
  // through a ref keeps load() stable, so a new api object never refetches.
  const apiRef = useRef(api);
  apiRef.current = api;

  const load = useCallback(async (): Promise<void> => {
    setLoadError(null);
    try {
      setDestinations(await apiRef.current.list());
    } catch (err) {
      setLoadError(err);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const run = async (action: () => Promise<void>, failedKey: string): Promise<void> => {
    try {
      await action();
      await load();
    } catch (err) {
      toast({ title: getErrorMessage(err, t(failedKey)), variant: "destructive" });
      // A refused etag is stale until the list is read again.
      await load();
    }
  };

  const sendTest = async (destination: Destination): Promise<void> => {
    try {
      const result = await api.test(destination.destinationId);
      toast(
        result.delivered
          ? {
              title: t("notificationDestinations.testDelivered", { name: destination.name, status: result.httpStatus }),
            }
          : {
              title: t("notificationDestinations.testRejected", { name: destination.name, status: result.httpStatus }),
              variant: "destructive",
            },
      );
    } catch (err) {
      toast({ title: getErrorMessage(err, t("notificationDestinations.testFailed")), variant: "destructive" });
    }
  };

  const confirmDelete = async (): Promise<void> => {
    if (!deleting) return;
    setDeletePending(true);
    await run(() => api.remove(deleting.destinationId), "notificationDestinations.deleteFailed");
    setDeletePending(false);
    setDeleting(null);
  };

  return (
    <section aria-label={t("notificationDestinations.title")} className="rounded-md border border-border p-6">
      <div className="mb-4 flex items-start justify-between gap-4">
        <div>
          <h2 className="text-lg font-semibold">{t("notificationDestinations.title")}</h2>
          <p className="text-sm text-muted-foreground">{t("notificationDestinations.description")}</p>
        </div>
        <Button onClick={() => setAdding(true)}>{t("notificationDestinations.add")}</Button>
      </div>

      {loadError ? (
        <LoadError title={t("notificationDestinations.loadFailed")} error={loadError} onRetry={() => void load()} />
      ) : destinations === null ? (
        <Skeleton className="h-16 w-full" />
      ) : destinations.length === 0 ? (
        <EmptyState title={t("notificationDestinations.empty")} description={t("notificationDestinations.emptyHint")} />
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead>
              <tr className="text-left text-muted-foreground">
                <th className="py-2 pr-4 font-medium">{t("notificationDestinations.name")}</th>
                <th className="py-2 pr-4 font-medium">{t("notificationDestinations.channelLabel")}</th>
                <th className="py-2 pr-4 font-medium">{t("notificationDestinations.webhook")}</th>
                <th className="py-2 pr-4 font-medium">{t("notificationDestinations.filter")}</th>
                <th className="py-2 pr-4 font-medium">{t("notificationDestinations.status")}</th>
                <th className="py-2 font-medium">{t("notificationDestinations.actions")}</th>
              </tr>
            </thead>
            <tbody>
              {destinations.map((destination) => (
                <tr key={destination.destinationId} className="border-t border-border align-top">
                  <td className="py-2 pr-4 font-medium">{destination.name}</td>
                  <td className="py-2 pr-4">
                    {t(
                      destination.channel === DestinationChannel.DISCORD
                        ? "notificationDestinations.channel.discord"
                        : "notificationDestinations.channel.slack",
                    )}
                  </td>
                  <td className="py-2 pr-4">
                    {destination.webhookHost}{" "}
                    <span className="text-muted-foreground">({destination.webhookFingerprint})</span>
                  </td>
                  <td className="py-2 pr-4">
                    {t("notificationDestinations.filterValue", {
                      severity: t(severityKey(destination.minSeverity)),
                      prefixes:
                        destination.eventTypePrefixes.length > 0
                          ? destination.eventTypePrefixes.join(", ")
                          : t("notificationDestinations.allEvents"),
                    })}
                  </td>
                  <td className="py-2 pr-4">
                    <div className="flex flex-col items-start gap-1">
                      <Switch
                        aria-label={t("notificationDestinations.enabledToggle", { name: destination.name })}
                        checked={destination.enabled}
                        onCheckedChange={(enabled) =>
                          void run(() => api.setEnabled(destination, enabled), "notificationDestinations.updateFailed")
                        }
                      />
                      {!destination.enabled ? (
                        <StatusBadge tone="warning">
                          {destination.disabledReason || t("notificationDestinations.disabled")}
                        </StatusBadge>
                      ) : null}
                    </div>
                  </td>
                  <td className="py-2">
                    <div className="flex flex-wrap gap-2">
                      <Button size="sm" variant="outline" onClick={() => void sendTest(destination)}>
                        {t("notificationDestinations.sendTest")}
                      </Button>
                      <Button size="sm" variant="outline" onClick={() => setReplacing(destination)}>
                        {t("notificationDestinations.replaceUrl")}
                      </Button>
                      <Button size="sm" variant="outline" onClick={() => setDeleting(destination)}>
                        {t("notificationDestinations.deleteAction", { name: destination.name })}
                      </Button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      <AddDestinationDialog
        open={adding}
        onOpenChange={setAdding}
        onCreate={async (input) => {
          await api.create(input);
          await load();
        }}
      />
      <ReplaceUrlDialog
        // A fresh dialog per target: the entered URL and any error never carry over to the next one.
        key={replacing?.destinationId ?? "none"}
        target={replacing}
        onClose={() => setReplacing(null)}
        onReplace={async (url) => {
          if (!replacing) return;
          try {
            await api.replaceWebhookUrl(replacing, url);
          } finally {
            await load();
          }
        }}
      />
      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(open) => {
          if (!open) setDeleting(null);
        }}
        title={t("notificationDestinations.deleteTitle", { name: deleting?.name ?? "" })}
        description={t("notificationDestinations.deleteDescription")}
        confirmLabel={t("notificationDestinations.delete")}
        cancelLabel={t("common.cancel")}
        onConfirm={() => void confirmDelete()}
        pending={deletePending}
      />
    </section>
  );
}
