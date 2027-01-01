import { type ApiClients, ChatRole, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, Markdown, Textarea } from "@minerva/ui";
import React from "react";

interface AiChatProps {
  apiClients: ApiClients;
  projectId: string;
}

interface Turn {
  role: ChatRole.USER | ChatRole.ASSISTANT;
  text: string;
  /** Tools the assistant looked at for this answer (names only). */
  tools?: string[];
}

/**
 * Read-only chat over the Project. The server keeps no history, so the session
 * lives here and the whole conversation is sent with every question. A failed
 * turn is not added to the history.
 */
export function AiChat({ apiClients, projectId }: AiChatProps): React.ReactElement {
  const { t } = useTranslation();
  const [history, setHistory] = React.useState<Turn[]>([]);
  const [draft, setDraft] = React.useState("");
  const [pendingQuestion, setPendingQuestion] = React.useState<string | null>(null);
  const [tools, setTools] = React.useState<string[]>([]);
  const [error, setError] = React.useState<string | null>(null);
  const controllerRef = React.useRef<AbortController | null>(null);

  React.useEffect(() => () => controllerRef.current?.abort(), []);

  const question = draft.trim();
  const busy = pendingQuestion !== null;

  const send = async (): Promise<void> => {
    if (question === "" || busy) return;
    const controller = new AbortController();
    controllerRef.current = controller;
    const messages = [...history, { role: ChatRole.USER, text: question } as Turn];
    setDraft("");
    setPendingQuestion(question);
    setTools([]);
    setError(null);
    try {
      let answer = "";
      const used: string[] = [];
      for await (const event of apiClients.ai.chat(
        { projectId, messages: messages.map(({ role, text }) => ({ role, text })) },
        { signal: controller.signal },
      )) {
        if (event.event.case === "toolCall") {
          const tool = event.event.value.tool;
          used.push(tool);
          setTools([...used]);
        } else if (event.event.case === "done") {
          answer = event.event.value.text;
        }
      }
      setHistory([...messages, { role: ChatRole.ASSISTANT, text: answer, tools: used }]);
    } catch (cause) {
      if (!controller.signal.aborted) {
        setError(getErrorMessage(cause, t("ai.chat.failed")));
      }
    } finally {
      setPendingQuestion(null);
    }
  };

  return (
    <section className="mt-6 rounded border p-4" aria-label={t("ai.chat.title")}>
      <h2 className="font-medium">{t("ai.chat.title")}</h2>
      <p className="mb-3 text-sm text-muted-foreground">{t("ai.chat.description")}</p>

      <ol className="mb-3 grid gap-2 text-sm">
        {history.map((turn, index) => (
          <li
            // biome-ignore lint/suspicious/noArrayIndexKey: history is append-only, so the index is a stable identity
            key={`${index}:${turn.role}`}
            className={turn.role === ChatRole.USER ? "font-medium whitespace-pre-wrap" : undefined}
          >
            {turn.role === ChatRole.USER ? turn.text : <Markdown body={turn.text} className="max-w-none text-sm" />}
            {turn.tools && turn.tools.length > 0 && (
              <span className="mt-1 block text-xs font-normal text-muted-foreground">
                {t("ai.chat.usedTools", { tools: turn.tools.join(", ") })}
              </span>
            )}
          </li>
        ))}
        {pendingQuestion !== null && <li className="font-medium">{pendingQuestion}</li>}
      </ol>

      {busy && (
        <p className="mb-3 text-sm text-muted-foreground" role="status">
          {tools.length === 0 ? t("ai.chat.thinking") : t("ai.chat.usedTools", { tools: tools.join(", ") })}
        </p>
      )}
      {error && (
        <p role="alert" className="mb-3 text-sm text-destructive">
          {error}
        </p>
      )}

      <div className="flex gap-2">
        <Textarea
          aria-label={t("ai.chat.question")}
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          rows={2}
          maxLength={16384}
        />
        <Button onClick={() => void send()} disabled={question === "" || busy}>
          {t("ai.chat.send")}
        </Button>
      </div>
    </section>
  );
}
