import { getErrorMessage, type OperatorApiClients, Scope, Severity } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, FormField, Select, Textarea, useToast } from "@minerva/ui";
import { useMutation, useQuery } from "@tanstack/react-query";
import React, { useState } from "react";

interface SendNotificationPanelProps {
  apiClients: OperatorApiClients;
}

// MAX_MESSAGE_BYTES mirrors services/notification/validate.go's
// maxEventTypeLength: the message becomes the resulting Notification's
// event_type verbatim (ADR-0056 - no special-casing versus any other source
// service's event), so it is capped the same way.
const MAX_MESSAGE_BYTES = 128;
const MESSAGE_ROWS = 3;

type TargetScope = Scope.PRINCIPAL | Scope.PROJECT | Scope.GLOBAL | Scope.OPERATOR;
type PrincipalKind = "user" | "serviceAccount";

const SCOPE_OPTIONS: { value: TargetScope; labelKey: string }[] = [
  { value: Scope.PRINCIPAL, labelKey: "operatorNotifications.scope.user" },
  { value: Scope.PROJECT, labelKey: "operatorNotifications.scope.project" },
  { value: Scope.GLOBAL, labelKey: "operatorNotifications.scope.everyone" },
  { value: Scope.OPERATOR, labelKey: "operatorNotifications.scope.operators" },
];

const PRINCIPAL_KIND_OPTIONS: { value: PrincipalKind; labelKey: string }[] = [
  { value: "user", labelKey: "operatorNotifications.recipient.user" },
  { value: "serviceAccount", labelKey: "operatorNotifications.recipient.serviceAccount" },
];

// SEVERITY_OPTIONS excludes UNSPECIFIED: the RPC defaults an unset severity
// to INFO server-side (notification-service-design.md's Severity doc
// comment), so this select starts on Info rather than offering a choice
// that means the same thing.
const SEVERITY_OPTIONS: { value: Severity; labelKey: string }[] = [
  { value: Severity.INFO, labelKey: "operatorNotifications.severity.info" },
  { value: Severity.WARNING, labelKey: "operatorNotifications.severity.warning" },
  { value: Severity.ERROR, labelKey: "operatorNotifications.severity.error" },
];

function RadioFieldset<V extends string | number>({
  legend,
  name,
  options,
  value,
  disabled,
  onChange,
}: {
  legend: string;
  name: string;
  options: { value: V; label: string }[];
  value: V;
  disabled: boolean;
  onChange: (value: V) => void;
}): React.ReactElement {
  return (
    <fieldset className="flex flex-col gap-2">
      <legend className="mb-1 text-sm font-medium">{legend}</legend>
      {options.map((option) => (
        <label key={option.value} className="flex items-center gap-2 text-sm">
          <input
            type="radio"
            name={name}
            checked={value === option.value}
            onChange={() => onChange(option.value)}
            disabled={disabled}
          />
          {option.label}
        </label>
      ))}
    </fieldset>
  );
}

/**
 * SendNotification (ADR-0056): lets an Operator author and send a
 * notification directly, guarded by is_operator alone - no extra IAM
 * permission gate. The message becomes the resulting notification's
 * event_type verbatim, the same as any other source service's event, so
 * there is no separate "title"/"body" split here.
 */
export function SendNotificationPanel({ apiClients }: SendNotificationPanelProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const [scope, setScope] = useState<TargetScope>(Scope.PRINCIPAL);
  const [severity, setSeverity] = useState<Severity>(Severity.INFO);
  const [principalKind, setPrincipalKind] = useState<PrincipalKind>("user");
  const [principalId, setPrincipalId] = useState("");
  const [projectId, setProjectId] = useState("");
  const [serviceAccountProjectId, setServiceAccountProjectId] = useState("");
  const [message, setMessage] = useState("");
  const [sentNotificationId, setSentNotificationId] = useState("");

  const isServiceAccountRecipient = scope === Scope.PRINCIPAL && principalKind === "serviceAccount";

  const { data: usersData } = useQuery({
    queryKey: ["users"],
    queryFn: () => apiClients.iamPlatformAdmin.listAllUsers({}),
    enabled: scope === Scope.PRINCIPAL && principalKind === "user",
  });

  const { data: projectsData } = useQuery({
    queryKey: ["projects"],
    queryFn: () => apiClients.projectAdmin.listProjects({}),
    enabled: scope === Scope.PROJECT || isServiceAccountRecipient,
  });

  const { data: serviceAccountsData } = useQuery({
    queryKey: ["service-accounts", serviceAccountProjectId],
    queryFn: () => apiClients.iamPlatformAdmin.listProjectServiceAccounts({ projectId: serviceAccountProjectId }),
    enabled: isServiceAccountRecipient && !!serviceAccountProjectId,
  });

  const sendMutation = useMutation({
    mutationFn: async () => {
      setSentNotificationId("");
      return await apiClients.notificationPlatform.sendNotification({
        scope,
        severity,
        principalId: scope === Scope.PRINCIPAL ? principalId : "",
        projectId: scope === Scope.PROJECT ? projectId : "",
        message,
      });
    },
    onSuccess: (result) => setSentNotificationId(result.notificationId),
    onError: (err) =>
      toast({ title: getErrorMessage(err, t("operatorNotifications.sendFailed")), variant: "destructive" }),
  });

  const messageBytes = new TextEncoder().encode(message).length;
  const targetMissing =
    (scope === Scope.PRINCIPAL && principalKind === "user" && !principalId) ||
    (isServiceAccountRecipient && (!serviceAccountProjectId || !principalId)) ||
    (scope === Scope.PROJECT && !projectId);
  const canSubmit = !targetMissing && !!message && messageBytes <= MAX_MESSAGE_BYTES && !sendMutation.isPending;
  const busy = sendMutation.isPending;

  const projectOptions = (projectsData?.projects ?? []).map((project) => ({
    value: project.projectId,
    label: `${project.name} (${project.projectId})`,
  }));

  return (
    <section aria-label={t("operatorNotifications.send")} className="rounded-md border border-border p-6">
      <h2 className="mb-2 text-lg font-semibold">{t("operatorNotifications.send")}</h2>
      <p className="mb-4 text-sm text-muted-foreground">{t("operatorNotifications.sendDescription")}</p>

      {sentNotificationId ? (
        <div role="status" className="mb-4 rounded-md border border-success bg-success-muted p-4 text-success">
          {t("operatorNotifications.sent", { id: sentNotificationId })}
        </div>
      ) : null}

      <form
        onSubmit={(e) => {
          e.preventDefault();
          sendMutation.mutate();
        }}
        className="flex max-w-md flex-col gap-4"
      >
        <RadioFieldset
          legend={t("operatorNotifications.sendTo")}
          name="notification-scope"
          options={SCOPE_OPTIONS.map((option) => ({ value: option.value, label: t(option.labelKey) }))}
          value={scope}
          disabled={busy}
          onChange={setScope}
        />

        {scope === Scope.PRINCIPAL && (
          <>
            <RadioFieldset
              legend={t("operatorNotifications.recipient.title")}
              name="notification-principal-kind"
              options={PRINCIPAL_KIND_OPTIONS.map((option) => ({ value: option.value, label: t(option.labelKey) }))}
              value={principalKind}
              disabled={busy}
              onChange={(kind) => {
                setPrincipalKind(kind);
                setPrincipalId("");
              }}
            />

            {principalKind === "user" && (
              <FormField label={t("operatorNotifications.userId")}>
                {(controlProps) => (
                  <Select
                    {...controlProps}
                    options={(usersData?.users ?? []).map((user) => ({
                      value: user.userId,
                      label: `${user.email} (${user.userId})`,
                    }))}
                    value={principalId}
                    onValueChange={setPrincipalId}
                    placeholder={t("operatorNotifications.selectUser")}
                    disabled={busy}
                  />
                )}
              </FormField>
            )}

            {principalKind === "serviceAccount" && (
              <>
                <FormField label={t("operatorNotifications.serviceAccountProject")}>
                  {(controlProps) => (
                    <Select
                      {...controlProps}
                      options={projectOptions}
                      value={serviceAccountProjectId}
                      onValueChange={(value) => {
                        setServiceAccountProjectId(value);
                        setPrincipalId("");
                      }}
                      placeholder={t("operatorNotifications.selectProject")}
                      disabled={busy}
                    />
                  )}
                </FormField>
                <FormField label={t("operatorNotifications.serviceAccountId")}>
                  {(controlProps) => (
                    <Select
                      {...controlProps}
                      options={(serviceAccountsData?.serviceAccounts ?? []).map((account) => ({
                        value: account.serviceAccountId,
                        label: `${account.name} (${account.serviceAccountId})`,
                      }))}
                      value={principalId}
                      onValueChange={setPrincipalId}
                      placeholder={t("operatorNotifications.selectServiceAccount")}
                      disabled={busy || !serviceAccountProjectId}
                    />
                  )}
                </FormField>
              </>
            )}
          </>
        )}

        {scope === Scope.PROJECT && (
          <FormField label={t("operatorNotifications.projectId")}>
            {(controlProps) => (
              <Select
                {...controlProps}
                options={projectOptions}
                value={projectId}
                onValueChange={setProjectId}
                placeholder={t("operatorNotifications.selectProject")}
                disabled={busy}
              />
            )}
          </FormField>
        )}

        <FormField label={t("operatorNotifications.severity.label")}>
          {(controlProps) => (
            <Select
              {...controlProps}
              options={SEVERITY_OPTIONS.map((option) => ({ value: String(option.value), label: t(option.labelKey) }))}
              value={String(severity)}
              onValueChange={(value) => setSeverity(Number(value) as Severity)}
              disabled={busy}
            />
          )}
        </FormField>

        <FormField
          label={t("operatorNotifications.message")}
          hint={t("operatorNotifications.bytes", { count: messageBytes, max: MAX_MESSAGE_BYTES })}
          error={
            messageBytes > MAX_MESSAGE_BYTES
              ? t("operatorNotifications.tooLong", { max: MAX_MESSAGE_BYTES })
              : undefined
          }
        >
          {(controlProps) => (
            <Textarea
              {...controlProps}
              value={message}
              onChange={(e) => setMessage(e.target.value)}
              rows={MESSAGE_ROWS}
              disabled={busy}
            />
          )}
        </FormField>

        <Button type="submit" disabled={!canSubmit} className="self-start">
          {busy ? t("operatorNotifications.sending") : t("operatorNotifications.sendButton")}
        </Button>
      </form>
    </section>
  );
}
