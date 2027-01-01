import { type Locale, SUPPORTED_LOCALES, setLocale, useTranslation } from "@minerva/i18n";
import { Select } from "@minerva/ui";
import React from "react";

/** Language picker for the top bar; the choice is persisted by `setLocale`. */
export function LocaleSwitcher(): React.ReactElement {
  const { t, i18n } = useTranslation();
  return (
    <Select
      aria-label={t("locale.label")}
      value={i18n.language}
      onValueChange={(value) => void setLocale(value as Locale)}
      options={SUPPORTED_LOCALES.map((locale) => ({ value: locale, label: t(`locale.${locale}`) }))}
    />
  );
}
