import { ActorType } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { FormField, Input, Select } from "@minerva/ui";
import React from "react";
import { type AuditFilters, actorTypeToParam, outcomeToParam } from "./audit-model";

/** Sentinel for "no filter": Radix Select cannot hold an empty value. */
const ALL = "all";

interface AuditFilterFormProps {
  filters: AuditFilters;
  onChange: (name: string, value: string) => void;
  /** The tenant view can narrow to Operator actions; the platform view is Operator-scoped already. */
  showOperatorOnly?: boolean;
}

export function AuditFilterForm({
  filters,
  onChange,
  showOperatorOnly = true,
}: AuditFilterFormProps): React.ReactElement {
  const { t } = useTranslation();
  const text = (name: keyof AuditFilters, label: string, type = "text") => (
    <FormField label={label}>
      {(controlProps) => (
        <Input
          {...controlProps}
          type={type}
          value={filters[name] as string}
          onChange={(e) => onChange(name, e.target.value)}
          autoComplete="off"
        />
      )}
    </FormField>
  );

  const secondaryActive =
    filters.actorId !== "" ||
    filters.actorType !== ActorType.UNSPECIFIED ||
    filters.action !== "" ||
    filters.resourceType !== "" ||
    filters.resourceId !== "" ||
    filters.operatorOnly;
  const [moreOpen, setMoreOpen] = React.useState(secondaryActive);
  // A filter set from a shared link or by the checkbox must stay visible, never narrowing the list unseen.
  React.useEffect(() => {
    if (secondaryActive) setMoreOpen(true);
  }, [secondaryActive]);

  const gridClass = "grid max-w-4xl gap-4 sm:grid-cols-2 lg:grid-cols-3";
  return (
    <div className="mb-4 flex flex-col gap-4">
      <div className={gridClass}>
        {text("from", t("audit.from"), "date")}
        {text("to", t("audit.to"), "date")}
        <FormField label={t("audit.outcome")}>
          {(controlProps) => (
            <Select
              {...controlProps}
              value={outcomeToParam(filters.outcome) || ALL}
              onValueChange={(value) => onChange("outcome", value === ALL ? "" : value)}
              options={[
                { value: ALL, label: t("audit.all") },
                { value: "success", label: t("audit.outcomeSuccess") },
                { value: "denied", label: t("audit.outcomeDenied") },
                { value: "error", label: t("audit.outcomeError") },
              ]}
            />
          )}
        </FormField>
      </div>
      <details open={moreOpen} onToggle={(e) => setMoreOpen(e.currentTarget.open)}>
        <summary className="cursor-pointer text-sm font-medium">{t("audit.moreFilters")}</summary>
        <div className={`${gridClass} mt-4`}>
          {text("actorId", t("audit.actorId"))}
          <FormField label={t("audit.actorType")}>
            {(controlProps) => (
              <Select
                {...controlProps}
                disabled={filters.operatorOnly}
                value={actorTypeToParam(filters.actorType) || ALL}
                onValueChange={(value) => onChange("actorType", value === ALL ? "" : value)}
                options={[
                  { value: ALL, label: t("audit.all") },
                  { value: "user", label: t("audit.actorUser") },
                  { value: "serviceAccount", label: t("audit.actorServiceAccount") },
                  { value: "operator", label: t("audit.actorOperator") },
                ]}
              />
            )}
          </FormField>
          {text("action", t("audit.action"))}
          {text("resourceType", t("audit.resourceType"))}
          {text("resourceId", t("audit.resourceId"))}
          {showOperatorOnly ? (
            <label className="flex items-center gap-2 self-end pb-2 text-sm font-medium">
              <input
                type="checkbox"
                checked={filters.operatorOnly}
                onChange={(e) => onChange("operatorOnly", e.target.checked ? "1" : "")}
              />
              {t("audit.operatorOnly")}
            </label>
          ) : null}
        </div>
      </details>
    </div>
  );
}
