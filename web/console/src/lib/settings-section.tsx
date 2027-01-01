import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@minerva/ui";
import React from "react";

/** One titled card of a Settings tab; each Section saves its own field group. */
export function SettingsSection({
  title,
  description,
  children,
}: {
  title: string;
  description?: string;
  children: React.ReactNode;
}): React.ReactElement {
  return (
    <Card>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        {description ? <CardDescription>{description}</CardDescription> : null}
      </CardHeader>
      <CardContent className="pt-3">{children}</CardContent>
    </Card>
  );
}
