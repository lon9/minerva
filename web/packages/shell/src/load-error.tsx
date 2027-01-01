import { getTraceId, isPermissionDenied } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, EmptyState } from "@minerva/ui";
import React from "react";

/**
 * Shown in place of a list that failed to load. A permission_denied failure is
 * not transient, so it explains the missing permission and points at Access
 * Requests instead of offering Retry; any other failure keeps Retry, which
 * refetches without a page reload.
 */
export function LoadError({
  title,
  error,
  onRetry,
}: {
  title: string;
  error?: unknown;
  onRetry: () => void;
}): React.ReactElement {
  const { t } = useTranslation();
  if (isPermissionDenied(error)) {
    return (
      <EmptyState
        role="alert"
        title={t("errors.permissionDeniedTitle")}
        description={t("errors.permissionDeniedBody")}
      />
    );
  }
  const traceId = getTraceId(error);
  return (
    <EmptyState
      role="alert"
      title={title}
      description={
        traceId ? (
          <>
            {t("errors.traceId")}: <code>{traceId}</code>
          </>
        ) : undefined
      }
      action={
        <Button variant="outline" onClick={onRetry}>
          {t("errors.retry")}
        </Button>
      }
    />
  );
}
