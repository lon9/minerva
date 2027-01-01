import * as React from "react";
import { cn } from "../utils/cn";
import { usePageTitle } from "./page-title";

export interface PageHeaderProps extends Omit<React.HTMLAttributes<HTMLElement>, "title"> {
  title: React.ReactNode;
  description?: React.ReactNode;
  breadcrumbs?: React.ReactNode;
  actions?: React.ReactNode;
}

function PageHeader({ title, description, breadcrumbs, actions, className, ...props }: PageHeaderProps) {
  usePageTitle(title);
  return (
    <header className={cn("flex flex-col gap-2 pb-6", className)} {...props}>
      {breadcrumbs}
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 flex-1 basis-80">
          <h1 className="truncate text-2xl font-semibold tracking-tight">{title}</h1>
          {description ? <p className="mt-1 text-sm text-muted-foreground">{description}</p> : null}
        </div>
        {actions ? <div className="flex shrink-0 items-center gap-2">{actions}</div> : null}
      </div>
    </header>
  );
}

export { PageHeader };
