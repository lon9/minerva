import { type AiCredential, AiProvider, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, FormField, Input, Select } from "@minerva/ui";
import { useMutation } from "@tanstack/react-query";
import React, { useState } from "react";

/** The values the form submits; baseUrl is already blanked for providers that do not use one. */
export interface AiCredentialFormValues {
  provider: AiProvider;
  baseUrl: string;
  /** Empty when editing and the stored key is to be kept. */
  apiKey: string;
  fastModel: string;
  smartModel: string;
}

export interface AiCredentialFormProps {
  /** The credential being edited; omitted to register a new one. */
  existing?: AiCredential;
  /** Persists the values (create or update) and refreshes the caller's queries. */
  onSave: (values: AiCredentialFormValues) => Promise<unknown>;
  onDone: () => void;
}

export function AiCredentialForm({ existing, onSave, onDone }: AiCredentialFormProps): React.ReactElement {
  const { t } = useTranslation();
  const [provider, setProvider] = useState<AiProvider>(existing?.provider ?? AiProvider.OPENAI_COMPATIBLE);
  const [baseUrl, setBaseUrl] = useState(existing?.baseUrl ?? "");
  const [apiKey, setApiKey] = useState("");
  const [fastModel, setFastModel] = useState(existing?.fastModel ?? "");
  const [smartModel, setSmartModel] = useState(existing?.smartModel ?? "");
  const [error, setError] = useState("");

  const needsBaseUrl = provider === AiProvider.OPENAI_COMPATIBLE;
  // An existing credential keeps its stored key when the field is left blank,
  // unless base_url changes: the server will not send the stored key elsewhere.
  const baseUrlChanged = existing !== undefined && needsBaseUrl && baseUrl !== existing.baseUrl;
  const keyOk = apiKey !== "" || (existing !== undefined && !baseUrlChanged);
  const canSubmit = keyOk && fastModel !== "" && smartModel !== "" && (!needsBaseUrl || baseUrl !== "");

  const save = useMutation({
    mutationFn: async () => {
      setError("");
      return await onSave({ provider, baseUrl: needsBaseUrl ? baseUrl : "", apiKey, fastModel, smartModel });
    },
    onSuccess: () => onDone(),
    onError: (err: unknown) => setError(getErrorMessage(err, t("ai.saveFailed"))),
  });

  return (
    <form
      className="grid gap-4"
      autoComplete="off"
      aria-label={existing ? t("ai.edit") : t("ai.register")}
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate();
      }}
    >
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}

      <FormField label={t("ai.form.provider")}>
        {(controlProps) => (
          <Select
            {...controlProps}
            disabled={existing !== undefined}
            options={[
              { value: String(AiProvider.OPENAI_COMPATIBLE), label: t("ai.provider.openaiCompatible") },
              { value: String(AiProvider.ANTHROPIC), label: t("ai.provider.anthropic") },
            ]}
            value={String(provider)}
            onValueChange={(next) => setProvider(Number(next))}
          />
        )}
      </FormField>

      {needsBaseUrl && (
        <FormField label={t("ai.form.baseUrl")}>
          {(controlProps) => (
            <Input
              {...controlProps}
              value={baseUrl}
              onChange={(e) => setBaseUrl(e.target.value)}
              placeholder="https://"
            />
          )}
        </FormField>
      )}

      <FormField label={t("ai.form.apiKey")} hint={existing ? t("ai.form.apiKeyKeep") : undefined}>
        {(controlProps) => (
          <Input
            {...controlProps}
            type="password"
            autoComplete="new-password"
            value={apiKey}
            onChange={(e) => setApiKey(e.target.value)}
          />
        )}
      </FormField>

      <FormField label={t("ai.form.fastModel")}>
        {(controlProps) => <Input {...controlProps} value={fastModel} onChange={(e) => setFastModel(e.target.value)} />}
      </FormField>

      <FormField label={t("ai.form.smartModel")}>
        {(controlProps) => (
          <Input {...controlProps} value={smartModel} onChange={(e) => setSmartModel(e.target.value)} />
        )}
      </FormField>

      <p className="text-sm text-muted-foreground">{t("ai.form.verifyNote")}</p>

      <div className="flex justify-end">
        <Button type="submit" disabled={!canSubmit || save.isPending}>
          {existing ? t("ai.save") : t("ai.registerSubmit")}
        </Button>
      </div>
    </form>
  );
}
