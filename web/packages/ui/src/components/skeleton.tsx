import * as React from "react";
import { cn } from "../utils/cn";

// Decorative placeholder; pair it with an aria-busy region or a visible loading label.
function Skeleton({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) {
  return <div aria-hidden="true" className={cn("animate-pulse rounded-md bg-muted", className)} {...props} />;
}

export { Skeleton };
