import { type FunctionTrigger, FunctionTriggerType } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, Input } from "@minerva/ui";
import React from "react";

// Mirrors the service-layer limits (ADR-0110); the server validates them too.
const MAX_BATCH_SIZE = 100;
const MAX_TRIGGERS = 10;

interface FunctionTriggersEditorProps {
  triggers: FunctionTrigger[];
  onChange: (triggers: FunctionTrigger[]) => void;
}

type TextKey = "name" | "topic" | "subscription" | "path";

// Only the PubSub trigger type exists, so it is not selectable; each row's
// spread carries its type through edits.
export function FunctionTriggersEditor({ triggers, onChange }: FunctionTriggersEditorProps): React.ReactElement {
  const { t } = useTranslation();
  const update = (index: number, patch: Partial<FunctionTrigger>): void =>
    onChange(triggers.map((trigger, i) => (i === index ? { ...trigger, ...patch } : trigger)));

  const add = (): void =>
    onChange([
      ...triggers,
      {
        name: "",
        type: FunctionTriggerType.PUBSUB,
        topic: "",
        subscription: "",
        batchSize: 1,
        path: "/",
      } as FunctionTrigger,
    ]);

  const remove = (index: number): void => onChange(triggers.filter((_, i) => i !== index));

  const textInput = (index: number, key: TextKey, placeholder: string, mono = false): React.ReactElement => (
    <Input
      aria-label={t(`functions.triggers.pubsub.${key}`, { n: index + 1 })}
      placeholder={placeholder}
      className={mono ? "w-40 font-mono" : "w-40"}
      value={triggers[index][key]}
      onChange={(event) => update(index, { [key]: event.target.value })}
    />
  );

  return (
    <fieldset className="grid gap-2">
      <legend className="mb-1 text-sm font-medium">{t("functions.triggers.pubsub.legend")}</legend>
      {triggers.map((_, index) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: trigger rows have no stable id
        <div key={index} className="flex flex-wrap items-center gap-2">
          {textInput(index, "name", t("functions.triggers.pubsub.namePlaceholder"))}
          {textInput(index, "topic", t("functions.triggers.pubsub.topicPlaceholder"))}
          {textInput(index, "subscription", t("functions.triggers.pubsub.subscriptionPlaceholder"))}
          <Input
            type="number"
            min={1}
            max={MAX_BATCH_SIZE}
            aria-label={t("functions.triggers.pubsub.batchSize", { n: index + 1 })}
            className="w-24"
            value={triggers[index].batchSize}
            onChange={(event) => update(index, { batchSize: Number(event.target.value) })}
          />
          {textInput(index, "path", "/path", true)}
          <Button
            type="button"
            variant="outline"
            aria-label={t("functions.triggers.pubsub.removeLabel", { n: index + 1 })}
            onClick={() => remove(index)}
          >
            {t("functions.triggers.pubsub.remove")}
          </Button>
        </div>
      ))}
      <div>
        <Button type="button" variant="outline" disabled={triggers.length >= MAX_TRIGGERS} onClick={add}>
          {t("functions.triggers.pubsub.add")}
        </Button>
      </div>
    </fieldset>
  );
}
