import { currentLocale, formatDateTime, formatRelativeTime } from "@minerva/i18n";
import { TimeCell } from "@minerva/ui";
import React from "react";

// google.protobuf.Timestamp as the generated clients expose it.
export interface ProtoTimestamp {
  seconds: bigint;
  nanos: number;
}

const MILLIS_PER_SECOND = 1000;
const NANOS_PER_MILLI = 1_000_000;

export function timestampToDate(ts: ProtoTimestamp): Date {
  return new Date(Number(ts.seconds) * MILLIS_PER_SECOND + Math.floor(ts.nanos / NANOS_PER_MILLI));
}

// Relative in the list, absolute (viewer's time zone) on hover (DES-23 decision 4).
export function TimestampCell({ timestamp }: { timestamp?: ProtoTimestamp }): React.ReactElement {
  if (timestamp === undefined) return <span className="text-muted-foreground">—</span>;
  const date = timestampToDate(timestamp);
  const locale = currentLocale();
  return <TimeCell value={date} relative={formatRelativeTime(date, locale)} absolute={formatDateTime(date, locale)} />;
}
