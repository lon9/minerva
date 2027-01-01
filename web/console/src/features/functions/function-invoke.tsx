import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import {
  Button,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
  FormField,
  Input,
  Select,
  Textarea,
} from "@minerva/ui";
import { useMutation } from "@tanstack/react-query";
import React, { useState } from "react";

// Must match the methods InvokeFunction accepts (ADR-0113).
const METHODS = ["GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"].map((method) => ({
  value: method,
  label: method,
}));

interface FunctionInvokeProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  functionId: string;
  name: string;
}

interface InvokeResult {
  statusCode: number;
  headers: Record<string, string>;
  body: string;
  truncated: boolean;
  durationMs: number;
}

/** A header line that is not "Name: value"; the caller words the message. */
export class HeaderLineError extends Error {
  constructor(readonly line: string) {
    super(`Invalid header line "${line}": expected "Name: value"`);
    this.name = "HeaderLineError";
  }
}

// One "Name: value" per line; blank lines are skipped.
export function parseHeaderLines(text: string): Record<string, string> {
  const headers: Record<string, string> = {};
  for (const line of text.split("\n")) {
    if (line.trim() === "") continue;
    const colon = line.indexOf(":");
    if (colon <= 0) throw new HeaderLineError(line.trim());
    headers[line.slice(0, colon).trim()] = line.slice(colon + 1).trim();
  }
  return headers;
}

export function FunctionInvoke({
  apiClients,
  projectId,
  environmentId,
  functionId,
}: FunctionInvokeProps): React.ReactElement {
  const { t } = useTranslation();
  const [method, setMethod] = useState("GET");
  const [path, setPath] = useState("/");
  const [headerText, setHeaderText] = useState("");
  const [body, setBody] = useState("");
  const [error, setError] = useState("");

  const invokeMutation = useMutation({
    mutationFn: async (): Promise<InvokeResult> => {
      setError("");
      const response = await apiClients.functionAdmin.invokeFunction({
        projectId,
        environmentId,
        functionId,
        method,
        path,
        headers: parseHeaderLines(headerText),
        body: new TextEncoder().encode(body),
      });
      return {
        statusCode: response.statusCode,
        headers: response.headers,
        // Always decoded to a string and rendered as a text node: the Function
        // is user code and its output is untrusted (ADR-0113).
        body: new TextDecoder().decode(response.body),
        truncated: response.truncated,
        durationMs: Number(response.durationMs),
      };
    },
    onError: (e) =>
      setError(
        e instanceof HeaderLineError
          ? t("functions.invoke.invalidHeader", { line: e.line })
          : getErrorMessage(e, t("functions.invoke.failed")),
      ),
  });

  const result = invokeMutation.data;

  return (
    <div className="grid max-w-3xl gap-6">
      <Card>
        <CardHeader>
          <CardTitle>{t("functions.tabs.invoke")}</CardTitle>
          <CardDescription>{t("functions.invoke.description")}</CardDescription>
        </CardHeader>
        <CardContent className="pt-3">
          <form
            className="grid gap-4"
            onSubmit={(event) => {
              event.preventDefault();
              invokeMutation.mutate();
            }}
          >
            <div className="grid gap-4 sm:grid-cols-[10rem_1fr]">
              <FormField label={t("functions.invoke.method")}>
                {(controlProps) => (
                  <Select {...controlProps} options={METHODS} value={method} onValueChange={setMethod} />
                )}
              </FormField>
              <FormField label={t("functions.invoke.path")}>
                {(controlProps) => (
                  <Input
                    {...controlProps}
                    className="font-mono"
                    value={path}
                    onChange={(e) => setPath(e.target.value)}
                  />
                )}
              </FormField>
            </div>
            <FormField label={t("functions.invoke.headers")}>
              {(controlProps) => (
                <Textarea
                  {...controlProps}
                  rows={3}
                  className="font-mono"
                  placeholder={t("functions.invoke.headersPlaceholder")}
                  value={headerText}
                  onChange={(e) => setHeaderText(e.target.value)}
                />
              )}
            </FormField>
            <FormField label={t("functions.invoke.body")}>
              {(controlProps) => (
                <Textarea
                  {...controlProps}
                  rows={4}
                  className="font-mono"
                  value={body}
                  onChange={(e) => setBody(e.target.value)}
                />
              )}
            </FormField>
            {error && (
              <p role="alert" className="text-sm text-destructive">
                {error}
              </p>
            )}
            <div>
              <Button type="submit" disabled={invokeMutation.isPending}>
                {t("functions.invoke.send")}
              </Button>
            </div>
          </form>
        </CardContent>
      </Card>

      {result && (
        <Card>
          <CardContent className="grid gap-3 pt-6 text-sm">
            <div>
              {t("functions.invoke.status")}: <span className="font-bold">{result.statusCode}</span> ·{" "}
              {t("functions.invoke.duration", { ms: result.durationMs })}
            </div>
            <pre className="overflow-auto rounded-md bg-muted p-3 font-mono text-xs">
              {Object.entries(result.headers)
                .map(([name, value]) => `${name}: ${value}`)
                .join("\n")}
            </pre>
            <pre className="overflow-auto whitespace-pre-wrap break-all rounded-md bg-muted p-3 font-mono text-xs">
              {result.body}
            </pre>
            {result.truncated && <p className="text-muted-foreground">{t("functions.invoke.truncated")}</p>}
          </CardContent>
        </Card>
      )}
    </div>
  );
}
