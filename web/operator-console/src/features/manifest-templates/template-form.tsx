import type { TemplateVersion } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, ConfirmDialog, FormField, Input, Textarea } from "@minerva/ui";
import { useState } from "react";
import { formatParameters, type ParsedParameter, parseParameters } from "./parameters";

export interface Draft {
  name: string;
  description: string;
  manifest: string;
  parameters: (ParsedParameter & { description?: string })[];
}

interface TemplateFormProps {
  /** Set when adding a version to an existing template. */
  name?: string;
  version?: TemplateVersion;
  pending: boolean;
  onSave: (draft: Draft) => void;
  onCancel: () => void;
}

/** Registers a new common template, or a new version of the one being viewed. */
export function TemplateForm({ name: existing, version, pending, onSave, onCancel }: TemplateFormProps) {
  const { t } = useTranslation();
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [manifest, setManifest] = useState(version?.manifest ?? "");
  const [lines, setLines] = useState(() => formatParameters(version?.parameters ?? []));
  const [confirming, setConfirming] = useState(false);
  const parsed = parseParameters(lines);
  const adding = existing !== undefined;
  const incomplete = manifest.trim() === "" || (!adding && name.trim() === "") || parsed.badLine > 0;
  const action = adding ? t("operatorManifestTemplates.addVersion") : t("operatorManifestTemplates.register");

  const draft = (): Draft => ({
    name: name.trim(),
    description,
    manifest,
    // The line form has no room for descriptions, so those of the viewed version are carried over.
    parameters: parsed.parameters.map((p) => {
      const known = version?.parameters.find((old) => old.name === p.name)?.description;
      return known ? { ...p, description: known } : p;
    }),
  });

  return (
    <section className="max-w-3xl space-y-3" aria-labelledby="template-form-heading">
      <h2 id="template-form-heading" className="text-xl font-semibold">
        {adding ? t("operatorManifestTemplates.newVersion", { name: existing }) : t("operatorManifestTemplates.new")}
      </h2>
      {!adding && (
        <>
          <FormField label={t("operatorManifestTemplates.name")}>
            {(props) => <Input {...props} value={name} onChange={(e) => setName(e.target.value)} />}
          </FormField>
          <FormField label={t("operatorManifestTemplates.summary")}>
            {(props) => (
              <Textarea {...props} rows={4} value={description} onChange={(e) => setDescription(e.target.value)} />
            )}
          </FormField>
        </>
      )}
      <FormField label={t("operatorManifestTemplates.manifest")}>
        {(props) => (
          <Textarea
            {...props}
            className="font-mono"
            rows={12}
            value={manifest}
            onChange={(e) => setManifest(e.target.value)}
          />
        )}
      </FormField>
      <FormField label={t("operatorManifestTemplates.parameters")}>
        {(props) => (
          <Textarea
            {...props}
            className="font-mono"
            rows={4}
            value={lines}
            onChange={(e) => setLines(e.target.value)}
          />
        )}
      </FormField>
      {parsed.badLine > 0 && (
        <p role="alert" className="text-destructive">
          {t("operatorManifestTemplates.badParameter", { line: parsed.badLine })}
        </p>
      )}
      <div className="flex gap-2">
        <Button disabled={incomplete || pending} onClick={() => setConfirming(true)}>
          {action}
        </Button>
        {adding && (
          <Button variant="outline" onClick={onCancel}>
            {t("operatorManifestTemplates.cancel")}
          </Button>
        )}
      </div>
      <ConfirmDialog
        open={confirming}
        onOpenChange={setConfirming}
        title={t("operatorManifestTemplates.confirmTitle")}
        description={t("operatorManifestTemplates.confirmDescription", { name: existing ?? name.trim() })}
        confirmLabel={action}
        cancelLabel={t("common.cancel")}
        destructive={false}
        onConfirm={() => {
          setConfirming(false);
          onSave(draft());
        }}
      />
    </section>
  );
}
