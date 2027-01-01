import { Code, ConnectError } from "@connectrpc/connect";
import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button } from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { lazy, Suspense, useState } from "react";
import { useBuildpacksAvailable } from "../../lib/use-buildpacks-available";
import { ConfigRevisionSelect } from "../configs/config-revision-select";
import { parseEnvText } from "../configs/env-text";
import { FunctionBuildProgress } from "./function-build-progress";
import {
  INLINE_MAX_BYTES,
  INLINE_MAX_FILES,
  INLINE_RUNTIMES,
  type InlineFileDraft,
  type InlineRuntime,
  RUNTIME_TEMPLATES,
  totalBytes,
  validateInlineFiles,
} from "./inline-source";
import { clearDraft, loadDraft, type SourceDraft, saveDraft } from "./source-draft";

// CodeMirror is loaded only when someone opens the editor (ADR-0114).
const CodeEditor = lazy(() => import("./code-editor"));

const RUNTIME_LABELS: Record<InlineRuntime, string> = { nodejs: "Node.js", python: "Python", go: "Go" };

const INPUT_CLASS = "w-full px-3 py-2 border border-input rounded bg-background text-foreground";

interface FunctionSourceEditorProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  functionId: string;
  name: string;
  // Empty or undefined: the version the Function runs, or a starter when it has no inline source yet.
  versionId?: string;
  onClose: () => void;
}

function starterDraft(runtime: string): SourceDraft {
  const known = (INLINE_RUNTIMES as readonly string[]).includes(runtime) ? (runtime as InlineRuntime) : "nodejs";
  const template = RUNTIME_TEMPLATES[known];
  return { runtime: known, entryPoint: template.entryPoint, files: template.files.map((f) => ({ ...f })) };
}

// FAILED_PRECONDITION is how the server says "no inline source here yet".
const isNoSource = (error: unknown): boolean => ConnectError.from(error).code === Code.FailedPrecondition;

export function FunctionSourceEditor({
  apiClients,
  projectId,
  environmentId,
  functionId,
  name,
  versionId,
  onClose,
}: FunctionSourceEditorProps): React.ReactElement {
  const { t } = useTranslation();
  const sourceQuery = useQuery({
    queryKey: ["function-source", projectId, environmentId, functionId, versionId ?? "active"],
    retry: false,
    refetchOnWindowFocus: false,
    queryFn: async (): Promise<SourceDraft | null> => {
      try {
        const source = await apiClients.functionAdmin.getFunctionSource({
          projectId,
          environmentId,
          functionId,
          functionVersionId: versionId ?? "",
        });
        return {
          runtime: source.runtime,
          entryPoint: source.entryPoint,
          files: source.files.map((f) => ({ path: f.path, content: f.content })),
        };
      } catch (error) {
        // A Function that was never deployed from inline files starts from a starter.
        if (!versionId && isNoSource(error)) return null;
        throw error;
      }
    },
  });

  return (
    <section className="mb-4 p-4 border border-input rounded" aria-label={t("functions.source.heading", { name })}>
      <div className="flex items-center justify-between mb-2">
        <h4 className="font-bold">{t("functions.source.heading", { name })}</h4>
        <Button type="button" onClick={onClose}>
          {t("functions.source.close")}
        </Button>
      </div>
      {sourceQuery.isPending && <div className="text-muted-foreground">{t("functions.source.loading")}</div>}
      {sourceQuery.isError && (
        <div className="text-destructive">
          {t("functions.source.error", {
            message: getErrorMessage(sourceQuery.error, t("functions.source.loadFailed")),
          })}
        </div>
      )}
      {sourceQuery.isSuccess && (
        <SourceForm
          apiClients={apiClients}
          projectId={projectId}
          environmentId={environmentId}
          functionId={functionId}
          versionId={versionId}
          serverDraft={sourceQuery.data}
        />
      )}
    </section>
  );
}

interface SourceFormProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  functionId: string;
  versionId?: string;
  serverDraft: SourceDraft | null;
}

function SourceForm({
  apiClients,
  projectId,
  environmentId,
  functionId,
  versionId,
  serverDraft,
}: SourceFormProps): React.ReactElement {
  const { t } = useTranslation();
  // An older version is shown as it was saved; only the running one resumes a local draft.
  const [draft, setDraft] = useState<SourceDraft>(
    () => (versionId ? serverDraft : (loadDraft(functionId) ?? serverDraft)) ?? starterDraft("nodejs"),
  );
  const [selected, setSelected] = useState(0);
  const [newPath, setNewPath] = useState("");
  const [error, setError] = useState("");
  const [buildId, setBuildId] = useState("");
  const [envText, setEnvText] = useState("");
  const [configRef, setConfigRef] = useState("");
  const queryClient = useQueryClient();
  // An inline source is built with Buildpacks.
  const buildpacksAvailable = useBuildpacksAvailable(apiClients, projectId);

  const update = (next: SourceDraft): void => {
    setDraft(next);
    if (!versionId) saveDraft(functionId, next);
  };
  const replaceFile = (index: number, file: InlineFileDraft): void =>
    update({ ...draft, files: draft.files.map((f, i) => (i === index ? file : f)) });

  const current = Math.min(selected, draft.files.length - 1);
  const file: InlineFileDraft | undefined = draft.files[current];
  const problems = validateInlineFiles(draft.files, t);
  const entryPointMissing = draft.entryPoint.trim() === "";

  const deployMutation = useMutation({
    mutationFn: async () => {
      setError("");
      setBuildId("");
      const parsedEnv = parseEnvText(envText, t);
      if (!parsedEnv.ok) throw new Error(t("functions.source.envVarsInvalid", { error: parsedEnv.error }));
      return await apiClients.functionAdmin.deployFunction({
        projectId,
        environmentId,
        functionId,
        runtime: draft.runtime,
        entryPoint: draft.entryPoint,
        container: { env: parsedEnv.pairs },
        configRef,
        source: {
          source: { case: "inline", value: { files: draft.files.map((f) => ({ path: f.path, content: f.content })) } },
        },
      });
    },
    onSuccess: async (response) => {
      setBuildId(response.buildId);
      clearDraft(functionId);
      await queryClient.invalidateQueries({ queryKey: ["function-versions", projectId, environmentId, functionId] });
      await queryClient.invalidateQueries({ queryKey: ["function-source", projectId, environmentId, functionId] });
    },
    onError: (err: unknown) => setError(getErrorMessage(err, t("functions.source.deployFailed"))),
  });

  const addFile = (): void => {
    update({ ...draft, files: [...draft.files, { path: newPath, content: "" }] });
    setSelected(draft.files.length);
    setNewPath("");
  };
  const deleteFile = (): void => {
    update({ ...draft, files: draft.files.filter((_, i) => i !== current) });
    setSelected(Math.max(0, current - 1));
  };

  return (
    <div className="space-y-2">
      {versionId && (
        <div className="p-2 text-muted-foreground">{t("functions.source.showingVersion", { version: versionId })}</div>
      )}
      <p className="text-sm text-muted-foreground">{t("functions.source.secretsWarning")}</p>

      <div className="grid grid-cols-2 gap-2 max-w-xl">
        <div>
          <label htmlFor={`source-runtime-${functionId}`} className="block text-sm font-medium">
            {t("functions.source.runtime")}
          </label>
          <select
            id={`source-runtime-${functionId}`}
            value={draft.runtime}
            onChange={(event) => update({ ...draft, runtime: event.target.value })}
            className={INPUT_CLASS}
          >
            {INLINE_RUNTIMES.map((runtime) => (
              <option key={runtime} value={runtime}>
                {RUNTIME_LABELS[runtime]}
              </option>
            ))}
          </select>
        </div>
        <div>
          <label htmlFor={`source-entry-point-${functionId}`} className="block text-sm font-medium">
            {t("functions.source.entryPoint")}
          </label>
          <input
            id={`source-entry-point-${functionId}`}
            type="text"
            value={draft.entryPoint}
            onChange={(event) => update({ ...draft, entryPoint: event.target.value })}
            className={INPUT_CLASS}
          />
        </div>
      </div>
      <div className="max-w-xl space-y-2">
        <label htmlFor={`source-env-${functionId}`} className="block text-sm font-medium">
          {t("functions.source.envVars")}
        </label>
        <textarea
          id={`source-env-${functionId}`}
          rows={3}
          placeholder={t("functions.source.envVarsPlaceholder")}
          value={envText}
          onChange={(event) => setEnvText(event.target.value)}
          className={`${INPUT_CLASS} font-mono text-sm`}
        />
        <ConfigRevisionSelect
          apiClients={apiClients}
          projectId={projectId}
          environmentId={environmentId}
          label={t("functions.source.config")}
          value={configRef}
          onChange={setConfigRef}
        />
      </div>
      <Button type="button" onClick={() => update(starterDraft(draft.runtime))}>
        {t("functions.source.replaceWithStarter")}
      </Button>

      {/* biome-ignore lint/a11y/useSemanticElements: a button group, not a form fieldset */}
      <div role="group" aria-label={t("functions.source.files")} className="flex flex-wrap gap-1">
        {draft.files.map((f, index) => (
          <Button
            // biome-ignore lint/suspicious/noArrayIndexKey: draft files have no stable id
            key={index}
            type="button"
            aria-pressed={index === current}
            aria-label={f.path}
            onClick={() => setSelected(index)}
          >
            {f.path || t("functions.source.noName")}
          </Button>
        ))}
      </div>

      {file && (
        <>
          <div className="flex items-end gap-2 max-w-xl">
            <div className="flex-1">
              <label htmlFor={`source-path-${functionId}`} className="block text-sm font-medium">
                {t("functions.source.filePath")}
              </label>
              <input
                id={`source-path-${functionId}`}
                type="text"
                value={file.path}
                onChange={(event) => replaceFile(current, { ...file, path: event.target.value })}
                className={INPUT_CLASS}
              />
            </div>
            <Button type="button" onClick={deleteFile}>
              {t("functions.source.deleteFile")}
            </Button>
          </div>
          <Suspense fallback={<div className="text-muted-foreground">{t("functions.source.loadingEditor")}</div>}>
            <CodeEditor
              value={file.content}
              onChange={(content) => replaceFile(current, { ...file, content })}
              path={file.path}
              ariaLabel={t("functions.source.fileContent")}
            />
          </Suspense>
        </>
      )}

      <div className="flex items-end gap-2 max-w-xl">
        <div className="flex-1">
          <label htmlFor={`source-new-path-${functionId}`} className="block text-sm font-medium">
            {t("functions.source.newFilePath")}
          </label>
          <input
            id={`source-new-path-${functionId}`}
            type="text"
            placeholder="lib/helpers.js"
            value={newPath}
            onChange={(event) => setNewPath(event.target.value)}
            className={INPUT_CLASS}
          />
        </div>
        <Button type="button" disabled={newPath === ""} onClick={addFile}>
          {t("functions.source.addFile")}
        </Button>
      </div>

      <div className="text-sm text-muted-foreground">
        {t("functions.source.usage", {
          count: draft.files.length,
          max: INLINE_MAX_FILES,
          kib: Math.ceil(totalBytes(draft.files) / 1024),
          maxKib: INLINE_MAX_BYTES / 1024,
        })}
      </div>
      {problems.length > 0 && (
        <ul role="alert" className="text-destructive list-disc pl-5">
          {problems.map((problem) => (
            <li key={problem}>{problem}</li>
          ))}
        </ul>
      )}
      {error && <div className="p-2 text-destructive">{t("functions.source.error", { message: error })}</div>}
      {buildId && (
        <FunctionBuildProgress
          key={buildId}
          apiClients={apiClients}
          projectId={projectId}
          environmentId={environmentId}
          functionId={functionId}
          buildId={buildId}
        />
      )}

      {!buildpacksAvailable && <p className="text-sm text-muted-foreground">{t("clusterArch.functionImageOnly")}</p>}
      <Button
        type="button"
        disabled={!buildpacksAvailable || problems.length > 0 || entryPointMissing || deployMutation.isPending}
        onClick={() => deployMutation.mutate()}
      >
        {t("functions.source.saveAndDeploy")}
      </Button>
    </div>
  );
}
