import { type ApiClients, getErrorMessage, ResourcePhase } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { FormDialog, FormField, Input, Switch } from "@minerva/ui";
import { useMutation, useQuery } from "@tanstack/react-query";
import React, { useState } from "react";
import {
  buildCreateWorkspaceRequest,
  type CreateWorkspaceInput,
  emptyWorkspaceForm,
  MAX_APPLICATIONS,
  MAX_TTL_MINUTES,
  type WorkspaceForm,
  type WorkspaceFormField,
} from "./workspace-model";

interface CreateWorkspaceDialogProps {
  readonly apiClients: ApiClients;
  readonly projectId: string;
  readonly environmentId: string;
  readonly open: boolean;
  readonly onClose: () => void;
  readonly onCreated: () => void;
}

const IMAGES_LIST_ID = "workspace-images";

/**
 * Creates a workspace. It reaches nothing unless asked: the internet is one switch, and each
 * Application of the Environment (a relay, Postgres, ...) is opened by ticking it and naming the
 * TCP ports. Both are fixed at creation and need their own permission, so the server may refuse.
 */
export function CreateWorkspaceDialog({
  open,
  onClose,
  ...rest
}: CreateWorkspaceDialogProps): React.ReactElement | null {
  // Mounted only while open, so every opening starts from an empty form.
  return open ? <CreateWorkspaceForm onClose={onClose} {...rest} /> : null;
}

function CreateWorkspaceForm({
  apiClients,
  projectId,
  environmentId,
  onClose,
  onCreated,
}: Omit<CreateWorkspaceDialogProps, "open">): React.ReactElement {
  const { t } = useTranslation();
  const [form, setForm] = useState<WorkspaceForm>(emptyWorkspaceForm);
  const [invalid, setInvalid] = useState<WorkspaceFormField | null>(null);
  const [serverError, setServerError] = useState("");

  const imagesQuery = useQuery({
    queryKey: ["workspace-images", projectId],
    queryFn: async () => await apiClients.workspaceAdmin.listWorkspaceImages({ projectId }),
  });
  const applicationsQuery = useQuery({
    queryKey: ["applications", projectId, environmentId],
    queryFn: async () => await apiClients.applicationAdmin.listApplications({ projectId, environmentId }),
  });
  const applications = (applicationsQuery.data?.applications ?? []).filter(
    (a) => a.status?.phase === ResourcePhase.AVAILABLE,
  );
  const prefix = imagesQuery.data?.projectImagePrefix ?? "";

  const createMutation = useMutation({
    mutationFn: async (request: CreateWorkspaceInput) => await apiClients.workspaceAdmin.createWorkspace(request),
    onSuccess: () => {
      onCreated();
      onClose();
    },
    onError: (error) => setServerError(getErrorMessage(error, t("workspaces.create.failed"))),
  });

  const toggleApplication = (name: string, checked: boolean): void => {
    const { [name]: _removed, ...others } = form.applicationAccess;
    setForm({ ...form, applicationAccess: checked ? { ...others, [name]: "" } : others });
  };
  const opened = Object.keys(form.applicationAccess);
  const atLimit = opened.length >= MAX_APPLICATIONS;
  const message = (field: WorkspaceFormField): string | undefined =>
    invalid === field ? t(`workspaces.create.invalid.${field}`) : undefined;

  const submit = (): void => {
    setServerError("");
    const result = buildCreateWorkspaceRequest({ projectId, environmentId }, form);
    if (!result.ok) {
      setInvalid(result.field);
      return;
    }
    setInvalid(null);
    createMutation.mutate(result.request);
  };

  return (
    <FormDialog
      open
      onOpenChange={(next) => !next && onClose()}
      title={t("workspaces.create.title")}
      error={serverError}
      onSubmit={submit}
      submitLabel={t("common.create")}
      cancelLabel={t("common.cancel")}
      closeLabel={t("common.close")}
      pending={createMutation.isPending}
    >
      <FormField label={t("common.name")} error={message("name")} hint={t("workspaces.create.nameHint")}>
        {(props) => (
          <Input
            {...props}
            value={form.name}
            autoComplete="off"
            onChange={(e) => setForm({ ...form, name: e.target.value })}
          />
        )}
      </FormField>
      <FormField
        label={t("workspaces.columns.image")}
        error={message("image")}
        hint={prefix === "" ? undefined : t("workspaces.create.imageHint", { prefix })}
      >
        {(props) => (
          <>
            <Input
              {...props}
              list={IMAGES_LIST_ID}
              value={form.image}
              autoComplete="off"
              onChange={(e) => setForm({ ...form, image: e.target.value })}
            />
            <datalist id={IMAGES_LIST_ID}>
              {(imagesQuery.data?.images ?? []).map((image) => (
                <option key={image} value={image} />
              ))}
            </datalist>
          </>
        )}
      </FormField>
      <FormField
        label={t("workspaces.create.ttl")}
        error={message("ttl")}
        hint={t("workspaces.create.ttlHint", { max: MAX_TTL_MINUTES })}
      >
        {(props) => (
          <Input
            {...props}
            value={form.ttlMinutes}
            inputMode="numeric"
            onChange={(e) => setForm({ ...form, ttlMinutes: e.target.value })}
          />
        )}
      </FormField>

      <fieldset className="grid gap-3 rounded-md border border-border p-3">
        <legend className="px-1 text-sm font-medium">{t("workspaces.create.access")}</legend>
        <p className="text-sm text-muted-foreground">{t("workspaces.create.accessHint")}</p>
        <div className="flex items-center justify-between gap-3">
          <label htmlFor="workspace-internet" className="text-sm">
            {t("workspaces.create.internet")}
            <span className="block text-xs text-muted-foreground">{t("workspaces.create.internetHint")}</span>
          </label>
          <Switch
            id="workspace-internet"
            checked={form.internet}
            onCheckedChange={(internet) => setForm({ ...form, internet })}
          />
        </div>
        <div className="grid gap-2">
          <p className="text-sm">{t("workspaces.create.applications", { max: MAX_APPLICATIONS })}</p>
          {applications.length === 0 && !applicationsQuery.isPending ? (
            <p className="text-xs text-muted-foreground">{t("workspaces.create.noApplications")}</p>
          ) : null}
          {applications.map((app) => {
            const checked = app.name in form.applicationAccess;
            return (
              <div key={app.applicationId} className="flex items-center gap-3">
                <label className="flex min-w-0 flex-1 items-center gap-2 text-sm">
                  <input
                    type="checkbox"
                    checked={checked}
                    disabled={!checked && atLimit}
                    onChange={(e) => toggleApplication(app.name, e.target.checked)}
                  />
                  <span className="truncate">{app.name}</span>
                </label>
                {checked ? (
                  <Input
                    aria-label={t("workspaces.create.portsOf", { name: app.name })}
                    placeholder={t("workspaces.create.portsPlaceholder")}
                    className="w-40"
                    inputMode="numeric"
                    value={form.applicationAccess[app.name] ?? ""}
                    onChange={(e) =>
                      setForm({ ...form, applicationAccess: { ...form.applicationAccess, [app.name]: e.target.value } })
                    }
                  />
                ) : null}
              </div>
            );
          })}
          {message("ports") ? (
            <p role="alert" className="text-xs text-destructive">
              {message("ports")}
            </p>
          ) : null}
          {opened.length > 0 ? <p className="text-xs text-warning">{t("workspaces.create.exfilWarning")}</p> : null}
        </div>
      </fieldset>
    </FormDialog>
  );
}
