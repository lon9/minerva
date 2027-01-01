import type { FunctionSchedule, FunctionTrigger } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button } from "@minerva/ui";
import React, { useState } from "react";
import { SettingsSection } from "../../lib/settings-section";
import { useFunctionContext } from "./function-context";
import { FunctionSchedulesEditor } from "./function-schedules-editor";
import { useUpdateFunctionSettings } from "./function-settings-update";
import { FunctionTriggersEditor } from "./function-triggers-editor";

export function FunctionTriggersTab(): React.ReactElement {
  const { t } = useTranslation();
  const { fn, apiClients } = useFunctionContext();
  const [schedules, setSchedules] = useState<FunctionSchedule[]>(fn.settings?.schedules ?? []);
  const [triggers, setTriggers] = useState<FunctionTrigger[]>(fn.settings?.triggers ?? []);
  const update = useUpdateFunctionSettings(apiClients, fn, {
    saved: "functions.triggers.saved",
    failed: "functions.triggers.failed",
  });

  return (
    <form
      className="grid max-w-4xl gap-6"
      onSubmit={(event) => {
        event.preventDefault();
        update.mutate({ schedules, triggers });
      }}
    >
      <SettingsSection title={t("functions.tabs.triggers")} description={t("functions.triggers.description")}>
        <div className="grid gap-6">
          <FunctionSchedulesEditor schedules={schedules} onChange={setSchedules} />
          <FunctionTriggersEditor triggers={triggers} onChange={setTriggers} />
        </div>
      </SettingsSection>
      <div>
        <Button type="submit" disabled={update.isPending}>
          {t("functions.triggers.save")}
        </Button>
      </div>
    </form>
  );
}
