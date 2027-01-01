import { useTranslation } from "@minerva/i18n";
import { Card, CardContent, CardHeader, CardTitle, Skeleton } from "@minerva/ui";
import React from "react";
import { Link } from "react-router-dom";
import { LoadError } from "./load-error";

interface DashboardCardProps {
  title: string;
  isPending: boolean;
  isError: boolean;
  error?: unknown;
  onRetry: () => void;
  /** Optional "view all" destination shown in the header. */
  to?: string;
  toLabel?: string;
  className?: string;
  children: React.ReactNode;
}

/** One dashboard section that loads, fails and retries independently of its neighbours. */
export function DashboardCard({
  title,
  isPending,
  isError,
  error,
  onRetry,
  to,
  toLabel,
  className,
  children,
}: DashboardCardProps): React.ReactElement {
  const { t } = useTranslation();
  return (
    <Card className={className}>
      <section aria-label={title}>
        <CardHeader className="flex-row items-center justify-between">
          <CardTitle>{title}</CardTitle>
          {to && toLabel && (
            <Link to={to} className="text-sm text-muted-foreground underline-offset-4 hover:underline">
              {toLabel}
            </Link>
          )}
        </CardHeader>
        <CardContent>
          {isError ? (
            <LoadError title={t("errors.sectionLoadFailed")} error={error} onRetry={onRetry} />
          ) : isPending ? (
            <Skeleton className="h-24 w-full" />
          ) : (
            children
          )}
        </CardContent>
      </section>
    </Card>
  );
}
