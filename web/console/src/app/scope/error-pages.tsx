import { useTranslation } from "@minerva/i18n";
import { Button, buttonVariants } from "@minerva/ui";
import React from "react";
import { Link } from "react-router-dom";

function ErrorPage({ title, body, role }: { title: string; body: string; role?: "alert" }): React.ReactElement {
  const { t } = useTranslation();
  return (
    <div role={role} className="mx-auto max-w-lg p-8 text-center">
      <h1 className="mb-2 text-2xl font-semibold">{title}</h1>
      <p className="mb-6 text-muted-foreground">{body}</p>
      <Link to="/" className={buttonVariants()}>
        {t("errors.goHome")}
      </Link>
    </div>
  );
}

export function ForbiddenPage(): React.ReactElement {
  const { t } = useTranslation();
  return <ErrorPage role="alert" title={t("errors.forbiddenTitle")} body={t("errors.forbiddenBody")} />;
}

export function LoadFailedPage({ onRetry }: { onRetry: () => void }): React.ReactElement {
  const { t } = useTranslation();
  return (
    <div role="alert" className="mx-auto max-w-lg p-8 text-center">
      <h1 className="mb-4 text-2xl font-semibold">{t("errors.loadFailedTitle")}</h1>
      <Button onClick={onRetry}>{t("errors.retry")}</Button>
    </div>
  );
}
