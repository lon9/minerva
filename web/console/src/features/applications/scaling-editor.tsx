import { ScalingMetric, type ScalingPolicy } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, FormField, Input, Select } from "@minerva/ui";
import React, { useState } from "react";

const DEFAULT_SCALING = { minReplicas: 1, maxReplicas: 3, metric: ScalingMetric.CPU, targetUtilization: 70 };
const MAX_TARGET_UTILIZATION = 100;

export interface ScalingValues {
  minReplicas: number;
  maxReplicas: number;
  metric: ScalingMetric;
  targetUtilization: number;
}

interface ScalingEditorProps {
  current?: ScalingPolicy;
  disabled: boolean;
  onSave: (scaling: ScalingValues) => void;
}

// Mirrors the server-side rules so obvious mistakes are caught before the RPC;
// the server stays the authority (application.proto ScalingPolicy). Returns the
// i18n key of the first violated rule, or "" when the values are valid.
export function scalingValidationKey(values: ScalingValues): string {
  if (!Number.isInteger(values.minReplicas) || values.minReplicas < 1) {
    return "applications.settings.scaling.minInvalid";
  }
  if (!Number.isInteger(values.maxReplicas) || values.maxReplicas < values.minReplicas) {
    return "applications.settings.scaling.maxInvalid";
  }
  if (
    !Number.isInteger(values.targetUtilization) ||
    values.targetUtilization < 1 ||
    values.targetUtilization > MAX_TARGET_UTILIZATION
  ) {
    return "applications.settings.scaling.targetInvalid";
  }
  return "";
}

export function ScalingEditor({ current, disabled, onSave }: ScalingEditorProps): React.ReactElement {
  const { t } = useTranslation();
  const initial = current && current.maxReplicas > 0 ? current : DEFAULT_SCALING;
  const [minReplicas, setMinReplicas] = useState(String(initial.minReplicas));
  const [maxReplicas, setMaxReplicas] = useState(String(initial.maxReplicas));
  const [metric, setMetric] = useState(String(initial.metric || ScalingMetric.CPU));
  const [targetUtilization, setTargetUtilization] = useState(String(initial.targetUtilization));
  const [validationKey, setValidationKey] = useState("");

  const values: ScalingValues = {
    minReplicas: Number(minReplicas),
    maxReplicas: Number(maxReplicas),
    metric: Number(metric) as ScalingMetric,
    targetUtilization: Number(targetUtilization),
  };
  // Compared with the stored policy, so Save turns off again once a save has been reloaded.
  const changed =
    values.minReplicas !== initial.minReplicas ||
    values.maxReplicas !== initial.maxReplicas ||
    values.metric !== (initial.metric || ScalingMetric.CPU) ||
    values.targetUtilization !== initial.targetUtilization;

  const handleSave = (): void => {
    const key = scalingValidationKey(values);
    setValidationKey(key);
    if (!key) {
      onSave(values);
    }
  };

  const metricOptions = [
    { value: String(ScalingMetric.CPU), label: t("applications.metric.cpu") },
    { value: String(ScalingMetric.MEMORY), label: t("applications.metric.memory") },
  ];

  return (
    <div className="grid max-w-md gap-4">
      {validationKey && (
        <p role="alert" className="text-sm text-destructive">
          {t(validationKey)}
        </p>
      )}
      <FormField label={t("applications.settings.scaling.min")}>
        {(controlProps) => (
          <Input {...controlProps} type="number" value={minReplicas} onChange={(e) => setMinReplicas(e.target.value)} />
        )}
      </FormField>
      <FormField label={t("applications.settings.scaling.max")}>
        {(controlProps) => (
          <Input {...controlProps} type="number" value={maxReplicas} onChange={(e) => setMaxReplicas(e.target.value)} />
        )}
      </FormField>
      <FormField label={t("applications.settings.scaling.metric")}>
        {(controlProps) => (
          <Select {...controlProps} options={metricOptions} value={metric} onValueChange={setMetric} />
        )}
      </FormField>
      <FormField label={t("applications.settings.scaling.target")}>
        {(controlProps) => (
          <Input
            {...controlProps}
            type="number"
            value={targetUtilization}
            onChange={(e) => setTargetUtilization(e.target.value)}
          />
        )}
      </FormField>
      <div>
        <Button disabled={disabled || !changed} onClick={handleSave}>
          {t("applications.settings.scaling.save")}
        </Button>
      </div>
    </div>
  );
}
