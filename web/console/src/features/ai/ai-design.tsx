import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, CodeBlock, Textarea } from "@minerva/ui";
import { useMutation } from "@tanstack/react-query";
import React from "react";
import { useNavigate } from "react-router-dom";

import { useScopePaths } from "../../lib/routing/scope-paths";
import { useManifestAvailable } from "../manifests/use-manifest-available";
import { waitForAiRun } from "./run-ai";

interface AiDesignProps {
  apiClients: ApiClients;
  projectId: string;
}

const MAX_REQUIREMENTS_LENGTH = 16384;

function Section({ title, items }: { title: string; items: string[] }): React.ReactElement | null {
  if (items.length === 0) return null;
  return (
    <div>
      <h3 className="font-medium">{title}</h3>
      <ul className="list-disc pl-5">
        {items.map((item) => (
          <li key={item}>{item}</li>
        ))}
      </ul>
    </div>
  );
}

/**
 * Turns requirements into a manifest. It does not apply it: where the manifest
 * service is installed, the button takes the manifest to the apply screen, and
 * the changes are reviewed there first (ADR-0179).
 */
export function AiDesign({ apiClients, projectId }: AiDesignProps): React.ReactElement {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const paths = useScopePaths();
  const { available: canApply } = useManifestAvailable(apiClients, projectId);
  const [draft, setDraft] = React.useState("");
  const requirements = draft.trim();

  // A design spends the project's LLM budget, so it only runs on an explicit click.
  // Waiting stops when the screen goes away; the run itself goes on.
  const abort = React.useRef(new AbortController());
  React.useEffect(() => {
    abort.current = new AbortController();
    return () => abort.current.abort();
  }, []);
  const design = useMutation({
    mutationFn: async (text: string) => {
      const started = await apiClients.ai.designArchitecture({ projectId, requirements: text });
      const run = await waitForAiRun(apiClients, projectId, started, abort.current.signal);
      return run.result.case === "design" ? run.result.value : null;
    },
  });
  const result = design.data;

  return (
    <section className="mt-6 rounded border p-4" aria-label={t("ai.design.title")}>
      <h2 className="font-medium">{t("ai.design.title")}</h2>
      <p className="mb-3 text-sm text-muted-foreground">
        {t(canApply ? "ai.design.descriptionWithButton" : "ai.design.description")}
      </p>

      <div className="flex gap-2">
        <Textarea
          aria-label={t("ai.design.requirements")}
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          rows={4}
          maxLength={MAX_REQUIREMENTS_LENGTH}
        />
        <Button onClick={() => design.mutate(requirements)} disabled={requirements === "" || design.isPending}>
          {t("ai.design.submit")}
        </Button>
      </div>

      {design.isPending && (
        <p className="mt-3 text-sm text-muted-foreground" role="status">
          {t("ai.design.working")}
        </p>
      )}
      {design.error && (
        <p role="alert" className="mt-3 text-sm text-destructive">
          {getErrorMessage(design.error, t("ai.design.failed"))}
        </p>
      )}

      {result && (
        <div className="mt-4 grid gap-4 text-sm">
          <p>{result.summary}</p>
          <Section title={t("ai.design.errors")} items={result.errors} />
          {result.valid && (
            <>
              <CodeBlock
                code={result.manifestYaml}
                copyLabel={t("ai.design.copy")}
                copiedLabel={t("ai.design.copied")}
              />
              <p className="text-muted-foreground">
                {t(canApply ? "ai.design.applyHintWithButton" : "ai.design.applyHint")}
              </p>
              {canApply && (
                <div>
                  <Button
                    onClick={() => navigate(paths.project("manifests"), { state: { manifest: result.manifestYaml } })}
                  >
                    {t("manifests.openFromDesign")}
                  </Button>
                </div>
              )}
              <div>
                <h3 className="font-medium">{t("ai.design.plan")}</h3>
                <ul>
                  {result.plan.map((entry) => (
                    <li key={`${entry.kind}/${entry.name}`}>
                      {entry.action} {entry.kind}/{entry.name}
                    </li>
                  ))}
                </ul>
              </div>
            </>
          )}
          <Section title={t("ai.design.unsupported")} items={result.unsupported} />
          <Section title={t("ai.design.assumptions")} items={result.assumptions} />
          <Section title={t("ai.design.notes")} items={result.designNotes} />
        </div>
      )}
    </section>
  );
}
