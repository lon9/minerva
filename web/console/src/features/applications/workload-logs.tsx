import {
  type ApiClients,
  followWorkloadLogs,
  getErrorMessage,
  type LogEntry,
  LogLevel,
  WorkloadKind,
} from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, Input, Select } from "@minerva/ui";
import React, { useEffect, useEffectEvent, useMemo, useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { stripAnsi } from "../../lib/ansi";

// Matches the server's default ceiling (workload-observability-design.md 9章) so
// a long Follow session cannot grow the DOM without bound.
const MAX_LOG_LINES = 1000;
const MILLIS_PER_SECOND = 1000;
const NANOS_PER_MILLI = 1_000_000;

interface LogFilters {
  pod: string;
  container: string;
  contains: string;
}

// The filters live in the URL query so a link to "the failing hour" can be shared.
const PARAM_BY_FILTER: Record<keyof LogFilters, string> = {
  pod: "logPod",
  container: "logContainer",
  contains: "logQ",
};
const RANGE_PARAM = "logRange";
const LEVEL_PARAM = "logLevel";
// Radix Select cannot hold an empty value, so "no filter" is a named option.
const ALL_LEVELS = "all";
const LEVELS = [
  { value: "info", level: LogLevel.INFO, labelKey: "workload.logs.levels.info" },
  { value: "warn", level: LogLevel.WARN, labelKey: "workload.logs.levels.warn" },
  { value: "error", level: LogLevel.ERROR, labelKey: "workload.logs.levels.error" },
] as const;
const FROM_PARAM = "logFrom";
const TO_PARAM = "logTo";
// A start/end the user typed, as opposed to "the last N minutes".
const CUSTOM_RANGE = "custom";
// Radix Select cannot hold an empty value, so "the server default" is a named option.
const DEFAULT_RANGE = "default";
const SECONDS_PER_MINUTE = 60;
// The server keeps 7 days (workload-observability-design.md 9章), so a longer range returns nothing more.
const RANGES = [
  { value: "15m", seconds: 15 * SECONDS_PER_MINUTE, labelKey: "workload.logs.ranges.minutes15" },
  { value: "1h", seconds: 60 * SECONDS_PER_MINUTE, labelKey: "workload.logs.ranges.hour1" },
  { value: "6h", seconds: 6 * 60 * SECONDS_PER_MINUTE, labelKey: "workload.logs.ranges.hours6" },
  { value: "24h", seconds: 24 * 60 * SECONDS_PER_MINUTE, labelKey: "workload.logs.ranges.hours24" },
  { value: "7d", seconds: 7 * 24 * 60 * SECONDS_PER_MINUTE, labelKey: "workload.logs.ranges.days7" },
] as const;

function rangeSeconds(value: string): number | undefined {
  return RANGES.find((range) => range.value === value)?.seconds;
}

function formatLogLine(entry: LogEntry): string {
  return `${entryTime(entry)} ${entry.pod}/${entry.container} ${stripAnsi(entry.message)}`;
}

function setOrDelete(params: URLSearchParams, key: string, value: string): void {
  if (value) params.set(key, value);
  else params.delete(key);
}

function downloadText(filename: string, text: string): void {
  const url = URL.createObjectURL(new Blob([text], { type: "text/plain" }));
  const link = document.createElement("a");
  link.href = url;
  link.download = filename;
  link.click();
  URL.revokeObjectURL(url);
}

interface WorkloadLogsProps {
  apiClients: ApiClients;
  projectId: string;
  environmentId: string;
  workloadKind: WorkloadKind;
  workloadId: string;
}

function entryTime(entry: LogEntry): string {
  if (!entry.time) {
    return "";
  }
  const millis = Number(entry.time.seconds) * MILLIS_PER_SECOND + Math.floor(entry.time.nanos / NANOS_PER_MILLI);
  return new Date(millis).toISOString();
}

interface Timestamp {
  seconds: bigint;
  nanos: number;
}

interface LogWindow {
  startTime?: Timestamp;
  endTime?: Timestamp;
  invalid?: boolean;
}

function toTimestamp(millis: number): Timestamp {
  return { seconds: BigInt(Math.floor(millis / MILLIS_PER_SECOND)), nanos: 0 };
}

function parseInstant(value: string): number | undefined {
  if (!value) return undefined;
  const millis = new Date(value).getTime();
  return Number.isNaN(millis) ? undefined : millis;
}

// A preset window starts `range` ago and ends now; a custom one uses the typed bounds
// (either may be empty). An empty range leaves both to the server's default. Following
// has no end, so the caller drops `end` for a live stream.
function windowOf(range: string, from: string, to: string): LogWindow {
  if (range === CUSTOM_RANGE) {
    const start = parseInstant(from);
    const end = parseInstant(to);
    if (start !== undefined && end !== undefined && end <= start) return { invalid: true };
    return {
      ...(start !== undefined ? { startTime: toTimestamp(start) } : {}),
      ...(end !== undefined ? { endTime: toTimestamp(end) } : {}),
    };
  }
  const seconds = rangeSeconds(range);
  if (seconds === undefined) return {};
  return { startTime: toTimestamp(Date.now() - seconds * MILLIS_PER_SECOND) };
}

const pad = (value: number): string => String(value).padStart(2, "0");

// <input type="datetime-local"> holds local time without a zone; the URL holds an instant.
function toLocalInput(iso: string): string {
  const millis = parseInstant(iso);
  if (millis === undefined) return "";
  const d = new Date(millis);
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function fromLocalInput(local: string): string {
  const millis = parseInstant(local);
  return millis === undefined ? "" : new Date(millis).toISOString();
}

function lastLines(entries: readonly LogEntry[]): readonly LogEntry[] {
  return entries.length > MAX_LOG_LINES ? entries.slice(entries.length - MAX_LOG_LINES) : entries;
}

// Streams rather than using a query cache: a Follow subscription never
// completes, so the entries are accumulated as they arrive and the stream is
// cancelled with the effect.
export function WorkloadLogs({
  apiClients,
  projectId,
  environmentId,
  workloadKind,
  workloadId,
}: WorkloadLogsProps): React.ReactElement {
  const { t } = useTranslation();
  const [params, setParams] = useSearchParams();
  const filters: LogFilters = useMemo(
    () => ({
      pod: params.get(PARAM_BY_FILTER.pod) ?? "",
      container: params.get(PARAM_BY_FILTER.container) ?? "",
      contains: params.get(PARAM_BY_FILTER.contains) ?? "",
    }),
    [params],
  );
  // A value the URL carries but this screen does not offer filters nothing.
  const levelOption = LEVELS.find((option) => option.value === params.get(LEVEL_PARAM));
  const minLevel = levelOption?.level ?? LogLevel.UNSPECIFIED;
  const range = params.get(RANGE_PARAM) ?? "";
  const from = params.get(FROM_PARAM) ?? "";
  const to = params.get(TO_PARAM) ?? "";
  const [draft, setDraft] = useState<LogFilters>(filters);
  const [fromDraft, setFromDraft] = useState(() => toLocalInput(from));
  const [toDraft, setToDraft] = useState(() => toLocalInput(to));
  const [follow, setFollow] = useState(false);
  const [paused, setPaused] = useState(false);
  const pausedRef = useRef(false);
  // Lines that arrive while paused are held back and shown on resume.
  const heldRef = useRef<LogEntry[]>([]);
  const [knownPods, setKnownPods] = useState<readonly string[]>([]);
  const [entries, setEntries] = useState<readonly LogEntry[]>([]);
  const [error, setError] = useState("");
  const [isLoading, setIsLoading] = useState(true);

  // The parent rebuilds the client set on every render (token refresh included);
  // keeping it in a ref stops that from restarting the log stream.
  const clientsRef = useRef(apiClients);
  useEffect(() => {
    clientsRef.current = apiClients;
  }, [apiClients]);

  // Translating the messages must not restart the stream when the language changes, so the effect reaches
  // `t` through Effect Events.
  const reportInvalidWindow = useEffectEvent(() => setError(t("workload.logs.invalidWindow")));
  const reportLoadFailure = useEffectEvent((cause: unknown) =>
    setError(getErrorMessage(cause, t("workload.logs.failed"))),
  );

  useEffect(() => {
    const controller = new AbortController();
    setError("");
    setIsLoading(true);
    heldRef.current = [];
    if (!follow) {
      setEntries([]);
    }

    const window = windowOf(range, from, to);
    if (window.invalid) {
      reportInvalidWindow();
      setIsLoading(false);
      return () => controller.abort();
    }

    const load = async (): Promise<void> => {
      const stream = followWorkloadLogs(
        clientsRef.current.workloadObs,
        {
          projectId,
          environmentId,
          workloadKind,
          workloadId,
          ...filters,
          minLevel,
          ...(window.startTime ? { startTime: window.startTime } : {}),
          ...(window.endTime && !follow ? { endTime: window.endTime } : {}),
          follow,
        },
        { signal: controller.signal },
      );
      const received: LogEntry[] = [];
      for await (const entry of stream) {
        if (follow) {
          if (pausedRef.current) {
            heldRef.current.push(entry);
          } else {
            setEntries((previous) => lastLines([...previous, entry]));
          }
        } else {
          received.push(entry);
        }
      }
      if (!follow) {
        setEntries(lastLines(received));
      }
    };

    load()
      .catch((cause: unknown) => {
        if (!controller.signal.aborted) {
          reportLoadFailure(cause);
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) {
          setIsLoading(false);
        }
      });

    return () => controller.abort();
  }, [projectId, environmentId, workloadKind, workloadId, filters, minLevel, range, from, to, follow]);

  // Pod suggestions come from the lines seen so far: there is no RPC that lists a workload's Pods.
  useEffect(() => {
    setKnownPods((previous) => {
      const seen = new Set(previous);
      for (const entry of entries) {
        if (entry.pod) seen.add(entry.pod);
      }
      return seen.size === previous.length ? previous : [...seen].sort();
    });
  }, [entries]);

  const updateParams = (change: (next: URLSearchParams) => void): void => {
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous);
        change(next);
        return next;
      },
      { replace: true },
    );
  };

  const handleApply = (event: React.FormEvent): void => {
    event.preventDefault();
    setEntries([]);
    updateParams((next) => {
      for (const key of Object.keys(PARAM_BY_FILTER) as Array<keyof LogFilters>) {
        if (draft[key]) next.set(PARAM_BY_FILTER[key], draft[key]);
        else next.delete(PARAM_BY_FILTER[key]);
      }
      if (range === CUSTOM_RANGE) {
        setOrDelete(next, FROM_PARAM, fromLocalInput(fromDraft));
        setOrDelete(next, TO_PARAM, fromLocalInput(toDraft));
      }
    });
  };

  const handleRange = (value: string): void => {
    setEntries([]);
    updateParams((next) => {
      setOrDelete(next, RANGE_PARAM, value);
      if (value !== CUSTOM_RANGE) {
        next.delete(FROM_PARAM);
        next.delete(TO_PARAM);
      }
    });
  };

  const handleLevel = (value: string): void => {
    setEntries([]);
    updateParams((next) => setOrDelete(next, LEVEL_PARAM, value));
  };

  const handleFollow = (checked: boolean): void => {
    pausedRef.current = false;
    setPaused(false);
    setFollow(checked);
  };

  const handlePause = (): void => {
    if (paused) {
      const held = heldRef.current;
      heldRef.current = [];
      pausedRef.current = false;
      setEntries((previous) => lastLines([...previous, ...held]));
    } else {
      pausedRef.current = true;
    }
    setPaused(!paused);
  };

  const handleDownload = (): void => {
    downloadText(`${workloadId}-logs.txt`, entries.map(formatLogLine).join("\n"));
  };

  const field = (id: string, label: string, key: keyof LogFilters, listId?: string): React.ReactElement => (
    <div>
      <label htmlFor={id} className="mb-1 block text-sm font-medium">
        {label}
      </label>
      <Input id={id} list={listId} value={draft[key]} onChange={(e) => setDraft({ ...draft, [key]: e.target.value })} />
    </div>
  );
  const podListId = `log-pods-${workloadId}`;

  return (
    <section aria-label={t("workload.logs.title")}>
      <h2 className="mb-3 text-lg font-semibold">{t("workload.logs.title")}</h2>
      <form onSubmit={handleApply} className="mb-2 flex flex-wrap items-end gap-3">
        <div>
          <label htmlFor={`log-range-${workloadId}`} className="mb-1 block text-sm font-medium">
            {t("workload.logs.range")}
          </label>
          <Select
            id={`log-range-${workloadId}`}
            value={range || DEFAULT_RANGE}
            onValueChange={(value) => handleRange(value === DEFAULT_RANGE ? "" : value)}
            options={[
              { value: DEFAULT_RANGE, label: t("workload.logs.ranges.default") },
              ...RANGES.map((option) => ({ value: option.value, label: t(option.labelKey) })),
              { value: CUSTOM_RANGE, label: t("workload.logs.ranges.custom") },
            ]}
          />
        </div>
        {range === CUSTOM_RANGE && (
          <>
            <div>
              <label htmlFor={`log-from-${workloadId}`} className="mb-1 block text-sm font-medium">
                {t("workload.logs.from")}
              </label>
              <Input
                id={`log-from-${workloadId}`}
                type="datetime-local"
                value={fromDraft}
                onChange={(e) => setFromDraft(e.target.value)}
              />
            </div>
            <div>
              <label htmlFor={`log-to-${workloadId}`} className="mb-1 block text-sm font-medium">
                {t("workload.logs.to")}
              </label>
              <Input
                id={`log-to-${workloadId}`}
                type="datetime-local"
                value={toDraft}
                onChange={(e) => setToDraft(e.target.value)}
              />
            </div>
          </>
        )}
        <div>
          <label htmlFor={`log-level-${workloadId}`} className="mb-1 block text-sm font-medium">
            {t("workload.logs.level")}
          </label>
          <Select
            id={`log-level-${workloadId}`}
            value={levelOption?.value ?? ALL_LEVELS}
            onValueChange={(value) => handleLevel(value === ALL_LEVELS ? "" : value)}
            options={[
              { value: ALL_LEVELS, label: t("workload.logs.levels.all") },
              ...LEVELS.map((option) => ({ value: option.value, label: t(option.labelKey) })),
            ]}
          />
        </div>
        {field(`log-pod-${workloadId}`, t("workload.logs.pod"), "pod", podListId)}
        <datalist id={podListId}>
          {knownPods.map((pod) => (
            <option key={pod} value={pod} />
          ))}
        </datalist>
        {field(`log-container-${workloadId}`, t("workload.logs.container"), "container")}
        {field(`log-contains-${workloadId}`, t("workload.logs.contains"), "contains")}
        <Button type="submit" variant="outline" size="sm">
          {t("workload.logs.apply")}
        </Button>
        <label className="flex items-center gap-1 text-sm">
          <input type="checkbox" checked={follow} onChange={(e) => handleFollow(e.target.checked)} />
          {t("workload.logs.follow")}
        </label>
        {follow && (
          <Button type="button" variant="outline" size="sm" onClick={handlePause}>
            {paused ? t("workload.logs.resume") : t("workload.logs.pause")}
          </Button>
        )}
        <Button type="button" variant="outline" size="sm" onClick={handleDownload} disabled={entries.length === 0}>
          {t("workload.logs.download")}
        </Button>
      </form>
      {levelOption && <p className="mb-2 text-sm text-muted-foreground">{t("workload.logs.levelHint")}</p>}
      {error && (
        <p role="alert" className="text-destructive">
          {error}
        </p>
      )}
      {!error && (!isLoading || follow) && entries.length === 0 && (
        <p className="text-muted-foreground">{t("workload.logs.empty")}</p>
      )}
      {!error && isLoading && !follow && entries.length === 0 && (
        <p className="text-muted-foreground">{t("workload.logs.loading")}</p>
      )}
      {entries.length > 0 && (
        <pre
          role="log"
          className="max-h-96 overflow-auto whitespace-pre-wrap rounded bg-muted p-3 text-xs"
          aria-label={t("workload.logs.ariaLabel", { id: workloadId })}
        >
          {entries.map(formatLogLine).join("\n")}
        </pre>
      )}
    </section>
  );
}
