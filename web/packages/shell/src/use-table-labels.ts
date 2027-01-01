import { useTranslation } from "@minerva/i18n";
import type { DataTableLabels } from "@minerva/ui";

/** DataTable strings shared by every list; only the filter label is per-screen. */
export function useTableLabels(filter: string): DataTableLabels {
  const { t } = useTranslation();
  return {
    filter,
    noResults: t("table.noResults"),
    previous: t("table.previous"),
    next: t("table.next"),
    pageOf: (page, total) => t("table.pageOf", { page, total }),
    count: (shown, total) => t("table.count", { shown, total }),
  };
}
