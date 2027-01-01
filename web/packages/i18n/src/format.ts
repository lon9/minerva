import type { Locale } from "./index";

const EMPTY = "—";

// Thresholds in seconds, largest first. The first unit whose size fits wins.
const RELATIVE_UNITS: ReadonlyArray<[Intl.RelativeTimeFormatUnit, number]> = [
  ["year", 365 * 24 * 3600],
  ["month", 30 * 24 * 3600],
  ["day", 24 * 3600],
  ["hour", 3600],
  ["minute", 60],
];
const NOW_THRESHOLD_SECONDS = 30;

function toDate(value: Date | string | number): Date | null {
  const date = value instanceof Date ? value : new Date(value);
  return Number.isNaN(date.getTime()) ? null : date;
}

export function formatNumber(value: number, locale: Locale): string {
  return new Intl.NumberFormat(locale).format(value);
}

export function formatDate(value: Date | string | number, locale: Locale, timeZone?: string): string {
  const date = toDate(value);
  if (!date) return EMPTY;
  return new Intl.DateTimeFormat(locale, { dateStyle: "medium", timeZone }).format(date);
}

export function formatDateTime(value: Date | string | number, locale: Locale, timeZone?: string): string {
  const date = toDate(value);
  if (!date) return EMPTY;
  // dateStyle and timeStyle cannot be combined with timeZoneName.
  return new Intl.DateTimeFormat(locale, {
    year: "numeric",
    month: locale === "ja" ? "numeric" : "short",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
    timeZoneName: "short",
    timeZone,
  }).format(date);
}

export function formatRelativeTime(value: Date | string | number, locale: Locale, now: Date = new Date()): string {
  const date = toDate(value);
  if (!date) return EMPTY;
  const rtf = new Intl.RelativeTimeFormat(locale, { numeric: "always" });
  const diffSeconds = Math.round((date.getTime() - now.getTime()) / 1000);
  const abs = Math.abs(diffSeconds);
  if (abs < NOW_THRESHOLD_SECONDS) return new Intl.RelativeTimeFormat(locale, { numeric: "auto" }).format(0, "second");
  const [unit, size] = RELATIVE_UNITS.find(([, s]) => abs >= s) ?? ["minute", 60];
  return rtf.format(Math.round(diffSeconds / size), unit);
}
