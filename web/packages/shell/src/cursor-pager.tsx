import { useTranslation } from "@minerva/i18n";
import { Button } from "@minerva/ui";
import React from "react";
import type { CursorPages } from "./use-cursor-pages";

/** Previous/Next buttons for a cursor-paged list; `nextToken` is the server's cursor for the following page. */
export function CursorPager({ pages, nextToken }: { pages: CursorPages; nextToken: string }): React.ReactElement {
  const { t } = useTranslation();
  return (
    <div className="mt-4 flex gap-2">
      <Button variant="outline" onClick={pages.goPrevious} disabled={!pages.canGoBack}>
        {t("table.previous")}
      </Button>
      <Button variant="outline" onClick={() => pages.goNext(nextToken)} disabled={nextToken === ""}>
        {t("table.next")}
      </Button>
    </div>
  );
}
