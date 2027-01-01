import type { FunctionSchedule } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, Input, Select, Textarea } from "@minerva/ui";
import React, { useState } from "react";

const METHODS = ["GET", "POST", "PUT", "PATCH", "DELETE"].map((method) => ({ value: method, label: method }));

interface FunctionSchedulesEditorProps {
  schedules: FunctionSchedule[];
  onChange: (schedules: FunctionSchedule[]) => void;
}

// formatHeaders renders headers one "Key: value" per line, the form
// parseHeaders reads back.
function formatHeaders(headers: Record<string, string>): string {
  return Object.entries(headers)
    .map(([key, value]) => `${key}: ${value}`)
    .join("\n");
}

// parseHeaders splits each line at its first colon; blank lines and lines
// without a colon or key are dropped.
function parseHeaders(text: string): Record<string, string> {
  const headers: Record<string, string> = {};
  for (const line of text.split("\n")) {
    const colon = line.indexOf(":");
    const key = colon < 0 ? "" : line.slice(0, colon).trim();
    if (key !== "") headers[key] = line.slice(colon + 1).trim();
  }
  return headers;
}

interface ScheduleRequestFieldsProps {
  index: number;
  schedule: FunctionSchedule;
  onChange: (patch: Partial<FunctionSchedule>) => void;
}

// The headers text is local state: parsing it on every keystroke and
// re-rendering from the parsed map would eat blank lines while typing.
function ScheduleRequestFields({ index, schedule, onChange }: ScheduleRequestFieldsProps): React.ReactElement {
  const { t } = useTranslation();
  const [headersText, setHeadersText] = useState(() => formatHeaders(schedule.headers ?? {}));
  const n = index + 1;
  return (
    <div className="w-full flex flex-wrap gap-2">
      <Textarea
        aria-label={t("functions.triggers.schedules.headers", { n })}
        placeholder={t("functions.triggers.schedules.headersPlaceholder")}
        rows={2}
        className="w-72 font-mono"
        value={headersText}
        onChange={(event) => {
          setHeadersText(event.target.value);
          onChange({ headers: parseHeaders(event.target.value) });
        }}
      />
      <Textarea
        aria-label={t("functions.triggers.schedules.body", { n })}
        placeholder={t("functions.triggers.schedules.bodyPlaceholder")}
        rows={2}
        className="w-72 font-mono"
        value={schedule.body}
        onChange={(event) => onChange({ body: event.target.value })}
      />
    </div>
  );
}

export function FunctionSchedulesEditor({ schedules, onChange }: FunctionSchedulesEditorProps): React.ReactElement {
  const { t } = useTranslation();
  // Rows have no id, so removing one bumps this to remount the rows and drop
  // the headers text each kept locally.
  const [generation, setGeneration] = useState(0);
  const update = (index: number, patch: Partial<FunctionSchedule>): void =>
    onChange(schedules.map((schedule, i) => (i === index ? { ...schedule, ...patch } : schedule)));

  const add = (): void =>
    onChange([
      ...schedules,
      { name: "", cron: "", method: "POST", path: "/", headers: {}, body: "" } as FunctionSchedule,
    ]);

  const remove = (index: number): void => {
    setGeneration((g) => g + 1);
    onChange(schedules.filter((_, i) => i !== index));
  };

  return (
    <fieldset className="grid gap-2">
      <legend className="mb-1 text-sm font-medium">{t("functions.triggers.schedules.legend")}</legend>
      {schedules.map((schedule, index) => {
        const n = index + 1;
        return (
          // biome-ignore lint/suspicious/noArrayIndexKey: rows have no id; the generation counter in the key resets state on reorder
          <div key={`${generation}-${index}`} className="flex flex-wrap items-center gap-2 border-b border-border pb-3">
            <Input
              aria-label={t("functions.triggers.schedules.name", { n })}
              placeholder={t("functions.triggers.schedules.namePlaceholder")}
              className="w-40"
              value={schedule.name}
              onChange={(event) => update(index, { name: event.target.value })}
            />
            <Input
              aria-label={t("functions.triggers.schedules.cron", { n })}
              placeholder="*/5 * * * *"
              className="w-40 font-mono"
              value={schedule.cron}
              onChange={(event) => update(index, { cron: event.target.value })}
            />
            <div className="w-28">
              <Select
                aria-label={t("functions.triggers.schedules.method", { n })}
                options={METHODS}
                value={schedule.method}
                onValueChange={(method) => update(index, { method })}
              />
            </div>
            <Input
              aria-label={t("functions.triggers.schedules.path", { n })}
              placeholder="/path"
              className="w-44 font-mono"
              value={schedule.path}
              onChange={(event) => update(index, { path: event.target.value })}
            />
            <Button
              type="button"
              variant="outline"
              aria-label={t("functions.triggers.schedules.removeLabel", { n })}
              onClick={() => remove(index)}
            >
              {t("functions.triggers.schedules.remove")}
            </Button>
            <ScheduleRequestFields index={index} schedule={schedule} onChange={(patch) => update(index, patch)} />
          </div>
        );
      })}
      <div>
        <Button type="button" variant="outline" onClick={add}>
          {t("functions.triggers.schedules.add")}
        </Button>
      </div>
    </fieldset>
  );
}
