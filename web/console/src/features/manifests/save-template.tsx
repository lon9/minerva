import { type ApiClients, getErrorMessage, ParameterType } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, Input, Textarea } from "@minerva/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { templatesKey } from "./template-panel";

interface Parameter {
  key: number;
  name: string;
  type: ParameterType;
  defaultValue: string;
}

const TYPES = [
  [ParameterType.STRING, "manifests.templates.type.string"],
  [ParameterType.INTEGER, "manifests.templates.type.integer"],
  [ParameterType.BOOLEAN, "manifests.templates.type.boolean"],
] as const;

interface SaveTemplateProps {
  apiClients: ApiClients;
  projectId: string;
  manifest: string;
}

/** Registers the manifest on screen as a new template. */
export function SaveTemplate({ apiClients, projectId, manifest }: SaveTemplateProps) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [parameters, setParameters] = useState<Parameter[]>([]);
  const nextKey = useRef(0);

  const save = useMutation({
    mutationFn: async () =>
      await apiClients.manifest.createTemplate({
        projectId,
        name,
        description,
        manifest,
        parameters: parameters.map((p) => ({
          name: p.name,
          type: p.type,
          ...(p.defaultValue === "" ? {} : { defaultValue: p.defaultValue }),
        })),
      }),
    onSuccess: () => {
      setOpen(false);
      setName("");
      setDescription("");
      setParameters([]);
      void queryClient.invalidateQueries({ queryKey: templatesKey(projectId) });
    },
  });

  const change = (key: number, patch: Partial<Parameter>) =>
    setParameters((current) => current.map((p) => (p.key === key ? { ...p, ...patch } : p)));

  if (!open) {
    return (
      <div>
        <Button variant="outline" disabled={manifest.trim() === ""} onClick={() => setOpen(true)}>
          {t("manifests.templates.saveAs")}
        </Button>
        {save.isSuccess && <p role="status">{t("manifests.templates.saved")}</p>}
      </div>
    );
  }
  return (
    <div className="grid max-w-2xl gap-2 rounded border border-border p-4 text-sm">
      <p className="text-muted-foreground">{t("manifests.templates.saveNote")}</p>
      <label htmlFor="template-name">{t("manifests.templates.name")}</label>
      <Input id="template-name" value={name} onChange={(e) => setName(e.target.value)} />
      <label htmlFor="template-description">{t("manifests.templates.description")}</label>
      <Textarea
        id="template-description"
        rows={4}
        value={description}
        onChange={(e) => setDescription(e.target.value)}
      />
      {parameters.map((p) => (
        <div key={p.key} className="flex flex-wrap items-center gap-2">
          <Input
            aria-label={t("manifests.templates.parameterName")}
            value={p.name}
            onChange={(e) => change(p.key, { name: e.target.value })}
          />
          <select
            aria-label={t("manifests.templates.parameterType")}
            className="rounded border border-input bg-background p-2"
            value={p.type}
            onChange={(e) => change(p.key, { type: Number(e.target.value) as ParameterType })}
          >
            {TYPES.map(([type, key]) => (
              <option key={type} value={type}>
                {t(key)}
              </option>
            ))}
          </select>
          <Input
            aria-label={t("manifests.templates.parameterDefault")}
            placeholder={t("manifests.templates.parameterDefault")}
            value={p.defaultValue}
            onChange={(e) => change(p.key, { defaultValue: e.target.value })}
          />
          <Button variant="outline" onClick={() => setParameters((all) => all.filter((o) => o.key !== p.key))}>
            {t("manifests.templates.removeParameter")}
          </Button>
        </div>
      ))}
      <div className="flex flex-wrap gap-2">
        <Button
          variant="outline"
          onClick={() =>
            setParameters((all) => [
              ...all,
              { key: nextKey.current++, name: "", type: ParameterType.STRING, defaultValue: "" },
            ])
          }
        >
          {t("manifests.templates.addParameter")}
        </Button>
        <Button disabled={name === "" || save.isPending} onClick={() => save.mutate()}>
          {t("manifests.templates.save")}
        </Button>
        <Button variant="outline" onClick={() => setOpen(false)}>
          {t("common.cancel")}
        </Button>
      </div>
      {save.error && (
        <p role="alert" className="text-destructive">
          {getErrorMessage(save.error, t("manifests.templates.failed"))}
        </p>
      )}
    </div>
  );
}
