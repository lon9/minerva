import { DatabasePlan } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { FormField, Input, Select, type SelectOption } from "@minerva/ui";
import React from "react";
import { PLAN_OPTIONS } from "./model";

/** Plans with the storage each one allows. */
export function usePlanOptions(): readonly SelectOption[] {
  const { t } = useTranslation();
  return PLAN_OPTIONS.map((option) => ({
    value: String(option.plan),
    label: t("databases.planOption", { name: option.label, max: option.maxStorageGb }),
  }));
}

export function PlanField({
  plan,
  onChange,
}: {
  plan: DatabasePlan;
  onChange: (plan: DatabasePlan) => void;
}): React.ReactElement {
  const { t } = useTranslation();
  const options = usePlanOptions();
  return (
    <FormField label={t("databases.planLabel")}>
      {(controlProps) => (
        <Select
          {...controlProps}
          options={options}
          value={String(plan)}
          onValueChange={(value) => onChange(Number(value) as DatabasePlan)}
        />
      )}
    </FormField>
  );
}

export function StorageField({
  value,
  onChange,
  min,
  hint,
  error,
}: {
  value: string;
  onChange: (value: string) => void;
  min?: number;
  hint?: string;
  error?: string;
}): React.ReactElement {
  const { t } = useTranslation();
  return (
    <FormField label={t("databases.storageLabel")} hint={hint} error={error}>
      {(controlProps) => (
        <Input
          {...controlProps}
          type="number"
          min={min ?? 1}
          value={value}
          onChange={(e) => onChange(e.target.value)}
        />
      )}
    </FormField>
  );
}

/** A labelled native checkbox; the form has no richer toggle component. */
export function CheckboxField({
  label,
  checked,
  onChange,
  disabled = false,
}: {
  label: string;
  checked: boolean;
  disabled?: boolean;
  onChange: (checked: boolean) => void;
}): React.ReactElement {
  return (
    <label className="flex items-center gap-2 text-sm">
      <input
        type="checkbox"
        checked={checked}
        disabled={disabled}
        onChange={(event) => onChange(event.target.checked)}
      />
      {label}
    </label>
  );
}
