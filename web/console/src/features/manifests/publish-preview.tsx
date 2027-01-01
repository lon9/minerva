import { type ApiClients, getErrorMessage, type Template } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { useQuery } from "@tanstack/react-query";
import { useEffect } from "react";

interface PublishPreviewProps {
  apiClients: ApiClients;
  projectId: string;
  template: Template;
  onLoaded: (loaded: boolean) => void;
}

/** Everything the organization will be able to read of the version being published. */
export function PublishPreview({ apiClients, projectId, template, onLoaded }: PublishPreviewProps) {
  const { t } = useTranslation();
  const version = useQuery({
    queryKey: ["manifest-template", projectId, template.templateId, template.latestVersion],
    queryFn: async () => {
      const got = await apiClients.manifest.getTemplate({
        projectId,
        templateId: template.templateId,
        version: template.latestVersion,
      });
      return got.version ?? null;
    },
    retry: false,
  });
  const loaded = Boolean(version.data);
  useEffect(() => onLoaded(loaded), [loaded, onLoaded]);

  if (version.error) {
    return (
      <p role="alert" className="text-sm text-destructive">
        {getErrorMessage(version.error, t("manifests.templates.failed"))}
      </p>
    );
  }
  if (!version.data) return null;
  return (
    <div className="grid gap-2 text-sm">
      {template.description && <p className="whitespace-pre-wrap">{template.description}</p>}
      <ul>
        {version.data.parameters.map((p) => (
          <li key={p.name} className="font-mono">
            {p.defaultValue === undefined ? p.name : `${p.name} = ${p.defaultValue}`}
            {p.description && <span className="text-muted-foreground"> {p.description}</span>}
          </li>
        ))}
      </ul>
      <pre className="max-h-64 overflow-auto rounded border border-border p-3 font-mono">{version.data.manifest}</pre>
    </div>
  );
}
