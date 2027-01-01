import type { PlanManifestResponse } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, Input } from "@minerva/ui";
import React from "react";
import { canAddValue } from "./model";

interface Props {
  plan: PlanManifestResponse;
  values: Record<string, string>;
  onValue: (secret: string, value: string) => void;
  onEnable: (service: string) => void;
  enabling: boolean;
}

/** What has to be done before the reviewed plan can be applied. */
export function PlanRequirements({ plan, values, onValue, onEnable, enabling }: Props): React.ReactElement | null {
  const { t } = useTranslation();
  if (plan.disabledServices.length === 0 && plan.missingSecrets.length === 0) return null;

  return (
    <div className="grid gap-4 rounded border border-warning/40 p-4">
      {plan.disabledServices.length > 0 && (
        <div>
          <p className="mb-2">{t("manifests.disabled")}</p>
          <div className="flex flex-wrap gap-2">
            {plan.disabledServices.map((service) => (
              <Button key={service} variant="outline" size="sm" disabled={enabling} onClick={() => onEnable(service)}>
                {t("manifests.enable", { service })}
              </Button>
            ))}
          </div>
        </div>
      )}
      {plan.missingSecrets.length > 0 && (
        <div className="grid gap-2">
          <h3 className="font-medium">{t("manifests.secrets")}</h3>
          <p className="text-sm text-muted-foreground">{t("manifests.secretsNote")}</p>
          {plan.missingSecrets.map((s) =>
            canAddValue(s) ? (
              <div key={`${s.name}/${s.version}`} className="grid gap-1 text-sm">
                <label htmlFor={`secret-value-${s.name}`}>{t("manifests.secretValue", { name: s.name })}</label>
                <Input
                  id={`secret-value-${s.name}`}
                  type="password"
                  autoComplete="off"
                  value={values[s.name] ?? ""}
                  onChange={(e) => onValue(s.name, e.target.value)}
                />
              </div>
            ) : (
              <p key={`${s.name}/${s.version}`} className="text-destructive">
                {t("manifests.secretBlocked", { name: s.name, version: s.version, next: s.nextVersion })}
              </p>
            ),
          )}
        </div>
      )}
    </div>
  );
}
