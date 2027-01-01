import { type ApiClients, type ConfigRevision, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, FormField, Input, Textarea } from "@minerva/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { parseEnvText } from "./env-text";

interface ConfigFormProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  onCreated: (revision: ConfigRevision) => void;
}

interface Ref {
  name: string;
  id: string;
  key: string;
}

// One NAME=ID:KEY per line; `line` is the 1-based number of the first bad line.
function parseRefs(text: string): { ok: true; refs: Ref[] } | { ok: false; line: number } {
  const refs: Ref[] = [];
  const lines = text.split(/\r?\n/);
  for (let i = 0; i < lines.length; i++) {
    if (lines[i].trim() === "") continue;
    const [name, rest = ""] = lines[i].split(/=(.*)/s);
    const colon = rest.indexOf(":");
    const id = rest.slice(0, colon);
    const key = rest.slice(colon + 1);
    if (name === "" || colon <= 0 || key === "") return { ok: false, line: i + 1 };
    refs.push({ name, id, key });
  }
  return { ok: true, refs };
}

// NAME=SECRET:VERSION, where VERSION is a positive number ("latest" cannot be referenced).
function parseSecretRefs(
  text: string,
): { ok: true; refs: { name: string; secret: string; version: number }[] } | { ok: false; line: number } {
  const parsed = parseRefs(text);
  if (!parsed.ok) return parsed;
  const lines = text.split(/\r?\n/).flatMap((line, i) => (line.trim() === "" ? [] : [i + 1]));
  const bad = parsed.refs.findIndex((ref) => !/^[1-9]\d{0,8}$/.test(ref.key));
  if (bad >= 0) return { ok: false, line: lines[bad] };
  return { ok: true, refs: parsed.refs.map(({ name, id, key }) => ({ name, secret: id, version: Number(key) })) };
}

export function ConfigForm({ apiClients, projectId, environmentId, onCreated }: ConfigFormProps): React.ReactElement {
  const { t } = useTranslation();
  const [configName, setConfigName] = useState("");
  const [valuesText, setValuesText] = useState("");
  const [secretRefsText, setSecretRefsText] = useState("");
  const [refsText, setRefsText] = useState("");
  const [kvRefsText, setKvRefsText] = useState("");
  const [error, setError] = useState("");
  const queryClient = useQueryClient();

  const hasEntries = [valuesText, secretRefsText, refsText, kvRefsText].some((text) => text.trim() !== "");

  const createMutation = useMutation({
    mutationFn: async () => {
      setError("");
      const fieldError = (field: string, detail: string): Error =>
        new Error(t("configs.form.fieldInvalid", { field, error: detail }));
      const valuesLabel = t("configs.form.values");
      const secretRefsLabel = t("configs.form.secretRefs");
      const refsLabel = t("configs.form.databaseRefs");
      const kvRefsLabel = t("configs.form.kvRefs");

      const values = parseEnvText(valuesText, t);
      if (!values.ok) throw fieldError(valuesLabel, values.error);
      const secretRefs = parseSecretRefs(secretRefsText);
      if (!secretRefs.ok)
        throw fieldError(secretRefsLabel, t("configs.form.secretRefLineInvalid", { line: secretRefs.line }));
      const refs = parseRefs(refsText);
      if (!refs.ok) throw fieldError(refsLabel, t("configs.form.refLineInvalid", { line: refs.line }));
      const kvRefs = parseRefs(kvRefsText);
      if (!kvRefs.ok) throw fieldError(kvRefsLabel, t("configs.form.kvRefLineInvalid", { line: kvRefs.line }));

      // A name may be set only once across the four; the server says the same,
      // but this fails before the round trip with the sources named.
      const sources = new Map<string, string>();
      const claim = (name: string, source: string): void => {
        const first = sources.get(name);
        if (first !== undefined) throw new Error(t("configs.form.duplicateName", { name, first, second: source }));
        sources.set(name, source);
      };
      for (const p of values.pairs) claim(p.name, valuesLabel);
      for (const r of secretRefs.refs) claim(r.name, secretRefsLabel);
      for (const r of refs.refs) claim(r.name, refsLabel);
      for (const r of kvRefs.refs) claim(r.name, kvRefsLabel);

      return await apiClients.configAdmin.createConfigRevision({
        projectId,
        environmentId,
        configName: configName.trim(),
        data: Object.fromEntries(values.pairs.map((p) => [p.name, p.value])),
        secretRefs: secretRefs.refs,
        databaseRefs: refs.refs.map(({ name, id, key }) => ({ name, databaseId: id, key })),
        kvRefs: kvRefs.refs.map(({ name, id, key }) => ({ name, kvStoreId: id, key })),
      });
    },
    onSuccess: async (revision) => {
      await queryClient.invalidateQueries({ queryKey: ["config-revisions"] });
      onCreated(revision);
    },
    onError: (err: unknown) => setError(getErrorMessage(err, t("configs.createFailed"))),
  });

  return (
    <form
      className="grid gap-4"
      aria-label={t("configs.create")}
      onSubmit={(event) => {
        event.preventDefault();
        createMutation.mutate();
      }}
    >
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}

      <FormField label={t("configs.form.name")}>
        {(controlProps) => (
          <Input
            {...controlProps}
            placeholder={t("configs.form.namePlaceholder")}
            value={configName}
            onChange={(e) => setConfigName(e.target.value)}
            autoComplete="off"
          />
        )}
      </FormField>

      <FormField label={t("configs.form.values")}>
        {(controlProps) => (
          <Textarea
            {...controlProps}
            rows={3}
            className="font-mono"
            placeholder={t("configs.form.valuesPlaceholder")}
            value={valuesText}
            onChange={(e) => setValuesText(e.target.value)}
          />
        )}
      </FormField>

      <FormField label={t("configs.form.secretRefs")}>
        {(controlProps) => (
          <Textarea
            {...controlProps}
            rows={2}
            className="font-mono"
            placeholder={t("configs.form.secretRefsPlaceholder")}
            value={secretRefsText}
            onChange={(e) => setSecretRefsText(e.target.value)}
          />
        )}
      </FormField>

      <FormField label={t("configs.form.databaseRefs")}>
        {(controlProps) => (
          <Textarea
            {...controlProps}
            rows={2}
            className="font-mono"
            placeholder={t("configs.form.databaseRefsPlaceholder")}
            value={refsText}
            onChange={(e) => setRefsText(e.target.value)}
          />
        )}
      </FormField>

      <FormField label={t("configs.form.kvRefs")}>
        {(controlProps) => (
          <Textarea
            {...controlProps}
            rows={2}
            className="font-mono"
            placeholder={t("configs.form.kvRefsPlaceholder")}
            value={kvRefsText}
            onChange={(e) => setKvRefsText(e.target.value)}
          />
        )}
      </FormField>

      <div className="flex justify-end">
        <Button type="submit" disabled={configName.trim() === "" || !hasEntries || createMutation.isPending}>
          {t("configs.form.submit")}
        </Button>
      </div>
    </form>
  );
}
