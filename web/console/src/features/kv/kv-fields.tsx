import type { KVEvictionPolicy, KVPlan } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { FormField, Select } from "@minerva/ui";
import React from "react";
import { EVICTION_OPTIONS, PLAN_OPTIONS } from "./model";

export function PlanField({ plan, onChange }: { plan: KVPlan; onChange: (plan: KVPlan) => void }): React.ReactElement {
  const { t } = useTranslation();
  const options = PLAN_OPTIONS.map((option) => ({
    value: String(option.plan),
    label: t("kv.planOption", { name: option.label, max: option.maxMemoryMb }),
  }));
  return (
    <FormField label={t("kv.planLabel")}>
      {(controlProps) => (
        <Select
          {...controlProps}
          options={options}
          value={String(plan)}
          onValueChange={(value) => onChange(Number(value) as KVPlan)}
        />
      )}
    </FormField>
  );
}

export function EvictionField({
  policy,
  onChange,
}: {
  policy: KVEvictionPolicy;
  onChange: (policy: KVEvictionPolicy) => void;
}): React.ReactElement {
  const { t } = useTranslation();
  const options = EVICTION_OPTIONS.map((option) => ({
    value: String(option.policy),
    label: t(`kv.eviction.${option.key}`),
  }));
  return (
    <FormField label={t("kv.evictionLabel")} hint={t("kv.evictionHint")}>
      {(controlProps) => (
        <Select
          {...controlProps}
          options={options}
          value={String(policy)}
          onValueChange={(value) => onChange(Number(value) as KVEvictionPolicy)}
        />
      )}
    </FormField>
  );
}
