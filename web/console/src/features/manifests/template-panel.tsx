import { type ApiClients, getErrorMessage, type Template, TemplateScope } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, ConfirmDialog } from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { PublishPreview } from "./publish-preview";

interface TemplatePanelProps {
  apiClients: ApiClients;
  projectId: string;
  disabled: boolean;
  onUse: (template: Template) => void;
  onDeleted: (templateId: string) => void;
}

export const templatesKey = (projectId: string) => ["manifest-templates", projectId];

type Action = "delete" | "publish" | "withdraw";

const scopeLabels = {
  [TemplateScope.ORGANIZATION]: "manifests.templates.scopeOrganization",
  [TemplateScope.COMMON]: "manifests.templates.scopeCommon",
} as const;

/** What can be done with a template besides using it: only its own project may change it. */
function actionsOf(template: Template): Action[] {
  if (template.scope === TemplateScope.COMMON) return [];
  if (template.scope === TemplateScope.ORGANIZATION) return ["withdraw"];
  return template.publishedVersion ? ["publish", "withdraw", "delete"] : ["publish", "delete"];
}

/**
 * The templates the Project can apply (ADR-0179): its own, those published to
 * its Organization and the common ones. Only the first page is shown.
 */
export function TemplatePanel({ apiClients, projectId, disabled, onUse, onDeleted }: TemplatePanelProps) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  // Publishing shows what is published first, and does nothing until that has loaded.
  const [previewed, setPreviewed] = useState(false);
  const [pending, setPending] = useState<{ action: Action; template: Template } | null>(null);
  const list = useQuery({
    queryKey: templatesKey(projectId),
    queryFn: async () => (await apiClients.manifest.listTemplates({ projectId, pageSize: 100 })).templates,
    retry: false,
  });
  const change = useMutation({
    mutationFn: async ({ action, template }: { action: Action; template: Template }) => {
      const { templateId } = template;
      if (action === "delete") {
        await apiClients.manifest.deleteTemplate({ projectId, templateId });
      } else if (action === "publish") {
        await apiClients.manifest.publishTemplate({ projectId, templateId, version: template.latestVersion });
      } else {
        // The owning project: an organization owner withdraws from wherever the template is listed.
        await apiClients.manifest.unpublishTemplate({ projectId: template.projectId || projectId, templateId });
      }
    },
    onSuccess: (_, { action, template }) => {
      setPending(null);
      // Withdrawn from here, another project's template can no longer be used.
      const gone = action === "delete" || template.scope === TemplateScope.ORGANIZATION;
      if (gone) onDeleted(template.templateId);
      void queryClient.invalidateQueries({ queryKey: templatesKey(projectId) });
    },
    onError: () => setPending(null),
  });

  const failure = list.error ?? change.error;
  const name = pending?.template.name ?? "";
  const dialog = {
    delete: {
      title: t("manifests.templates.deleteTitle", { name }),
      note: t("manifests.templates.deleteNote"),
      confirm: t("manifests.templates.delete"),
    },
    publish: {
      title: t("manifests.templates.publishTitle", { name, version: pending?.template.latestVersion }),
      note: t("manifests.templates.publishNote"),
      confirm: t("manifests.templates.publish"),
    },
    withdraw: {
      title: t("manifests.templates.withdrawTitle", { name }),
      note: t("manifests.templates.withdrawNote"),
      confirm: t("manifests.templates.withdraw"),
    },
  }[pending?.action ?? "delete"];
  const buttons = {
    delete: { label: "manifests.templates.delete", named: "manifests.templates.deleteNamed" },
    publish: { label: "manifests.templates.publish", named: "manifests.templates.publishNamed" },
    withdraw: { label: "manifests.templates.withdraw", named: "manifests.templates.withdrawNamed" },
  } as const;
  const ask = (action: Action, template: Template) => {
    setPreviewed(false);
    setPending({ action, template });
  };

  return (
    <section className="grid gap-2" aria-labelledby="templates-heading">
      <h2 id="templates-heading" className="font-semibold">
        {t("manifests.templates.title")}
      </h2>
      {failure && (
        <p role="alert" className="text-destructive">
          {getErrorMessage(failure, t("manifests.templates.failed"))}
        </p>
      )}
      {list.data?.length === 0 && <p className="text-sm text-muted-foreground">{t("manifests.templates.none")}</p>}
      <ul className="grid gap-2">
        {(list.data ?? []).map((template) => (
          <li key={template.templateId} className="flex flex-wrap items-center gap-2 text-sm">
            <span className="font-medium">{template.name}</span>
            <span className="rounded border border-border px-1 text-xs">
              {t(scopeLabels[template.scope as keyof typeof scopeLabels] ?? "manifests.templates.scopeProject")}
            </span>
            <span className="text-muted-foreground">
              {t("manifests.templates.version", { version: template.latestVersion })}
            </span>
            {template.scope === TemplateScope.PROJECT && template.publishedVersion > 0 && (
              <span className="text-muted-foreground">
                {t("manifests.templates.published", { version: template.publishedVersion })}
              </span>
            )}
            <span className="whitespace-pre-wrap text-muted-foreground">{template.description}</span>
            <Button
              variant="outline"
              disabled={disabled}
              onClick={() => onUse(template)}
              aria-label={t("manifests.templates.useNamed", { name: template.name })}
            >
              {t("manifests.templates.use")}
            </Button>
            {actionsOf(template).map((action) => (
              <Button
                key={action}
                variant="outline"
                disabled={disabled}
                onClick={() => ask(action, template)}
                aria-label={t(buttons[action].named, { name: template.name })}
              >
                {t(buttons[action].label)}
              </Button>
            ))}
          </li>
        ))}
      </ul>
      <ConfirmDialog
        open={pending !== null}
        onOpenChange={(open) => !open && setPending(null)}
        title={dialog.title}
        description={dialog.note}
        details={
          pending?.action === "publish" ? (
            <PublishPreview
              apiClients={apiClients}
              projectId={projectId}
              template={pending.template}
              onLoaded={setPreviewed}
            />
          ) : undefined
        }
        destructive={pending?.action !== "publish"}
        confirmLabel={dialog.confirm}
        cancelLabel={t("common.cancel")}
        pending={change.isPending}
        onConfirm={() => {
          if (pending && (pending.action !== "publish" || previewed)) change.mutate(pending);
        }}
      />
    </section>
  );
}
