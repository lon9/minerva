import { ParameterType, type TemplateVersion } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, Input } from "@minerva/ui";

interface TemplateParametersProps {
  name: string;
  /** What has to be prepared before applying, as the author wrote it. */
  description: string;
  version: TemplateVersion;
  values: Record<string, string>;
  disabled: boolean;
  onValue: (name: string, value: string) => void;
  onClose: () => void;
}

/** The inputs of the chosen template. A blank input takes the default. */
export function TemplateParameters({
  name,
  description,
  version,
  values,
  disabled,
  onValue,
  onClose,
}: TemplateParametersProps) {
  const { t } = useTranslation();
  return (
    <div className="grid max-w-xl gap-2 text-sm">
      <p className="font-medium">{t("manifests.templates.using", { name, version: version.version })}</p>
      {description && <p className="whitespace-pre-wrap text-muted-foreground">{description}</p>}
      {version.parameters.map((p) => {
        const id = `template-parameter-${p.name}`;
        const common = { id, value: values[p.name] ?? "", disabled };
        return (
          <div key={p.name} className="grid gap-1">
            <label htmlFor={id}>{p.name}</label>
            {p.type === ParameterType.BOOLEAN ? (
              <select
                {...common}
                className="rounded border border-input bg-background p-2"
                onChange={(e) => onValue(p.name, e.target.value)}
              >
                <option value="">{p.defaultValue ?? ""}</option>
                <option value="true">true</option>
                <option value="false">false</option>
              </select>
            ) : (
              <Input
                {...common}
                inputMode={p.type === ParameterType.INTEGER ? "numeric" : undefined}
                placeholder={p.defaultValue}
                onChange={(e) => onValue(p.name, e.target.value)}
              />
            )}
            {p.description && <span className="text-muted-foreground">{p.description}</span>}
          </div>
        );
      })}
      <div>
        <Button variant="outline" disabled={disabled} onClick={onClose}>
          {t("manifests.templates.writeInstead")}
        </Button>
      </div>
    </div>
  );
}
