import { Slot } from "@radix-ui/react-slot";
import * as React from "react";
import { cn } from "../utils/cn";

export const tableLinkClassName =
  "font-medium text-primary underline-offset-4 hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring rounded-sm";

export interface TableLinkProps extends React.AnchorHTMLAttributes<HTMLAnchorElement> {
  /** Render the child (e.g. a router `Link`) instead of an `<a>`. */
  asChild?: boolean;
}

// The one link style for names inside tables, shared by both Consoles so the
// primary action of a row always looks like a link.
const TableLink = React.forwardRef<HTMLAnchorElement, TableLinkProps>(({ asChild, className, ...props }, ref) => {
  const Comp = asChild ? Slot : "a";
  return <Comp ref={ref} className={cn(tableLinkClassName, className)} {...props} />;
});
TableLink.displayName = "TableLink";

export { TableLink };
