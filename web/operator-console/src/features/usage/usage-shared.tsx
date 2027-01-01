import { useTranslation } from "@minerva/i18n";
import { FormField, Select } from "@minerva/ui";
import React from "react";
import { METERS, RANGE_DAYS, type RangeKey, rangeSeconds } from "./model";

const MILLIS_PER_SECOND = 1000;
export const RANGE_KEYS = Object.keys(RANGE_DAYS) as RangeKey[];

const RANGE_LABEL_KEYS: Record<RangeKey, string> = {
  "7d": "operatorUsage.range.days7",
  "30d": "operatorUsage.range.days30",
  "90d": "operatorUsage.range.days90",
};

export function nowSeconds(): number {
  return Math.floor(Date.now() / MILLIS_PER_SECOND);
}

export function timeRange(key: RangeKey): { startTime: { seconds: bigint }; endTime: { seconds: bigint } } {
  const { startSeconds, endSeconds } = rangeSeconds(key, nowSeconds());
  return { startTime: { seconds: BigInt(startSeconds) }, endTime: { seconds: BigInt(endSeconds) } };
}

export function formatPeriod(seconds: bigint | undefined): string {
  return seconds === undefined
    ? "-"
    : `${new Date(Number(seconds) * MILLIS_PER_SECOND).toISOString().slice(0, 16).replace("T", " ")} UTC`;
}

/** A `?range=` value; anything unknown means the 30-day default. */
export function rangeFromParam(value: string): RangeKey {
  return RANGE_KEYS.find((key) => key === value) ?? "30d";
}

/** A `?meter=` value; anything unknown means the first meter. */
export function meterFromParam(value: string): string {
  return METERS.find((meter) => meter === value) ?? METERS[0];
}

export function RangeSelect({
  label,
  value,
  onChange,
}: {
  label: string;
  value: RangeKey;
  onChange: (key: RangeKey) => void;
}): React.ReactElement {
  const { t } = useTranslation();
  const options = RANGE_KEYS.map((key) => ({ value: key, label: t(RANGE_LABEL_KEYS[key]) }));
  return (
    <FormField label={label}>
      {(controlProps) => (
        <Select
          {...controlProps}
          options={options}
          value={value}
          onValueChange={(next) => onChange(rangeFromParam(next))}
        />
      )}
    </FormField>
  );
}
