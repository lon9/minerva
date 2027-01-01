import type { ApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { FormField, Select } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";

interface RoleSelectProps {
  apiClients: ApiClients;
  projectId: string;
  value: string;
  onChange: (roleId: string) => void;
  label: string;
}

export function RoleSelect({ apiClients, projectId, value, onChange, label }: RoleSelectProps): React.ReactElement {
  const { t } = useTranslation();
  const { data: rolesData } = useQuery({
    queryKey: ["role-options", projectId],
    queryFn: async () => await apiClients.iamAdmin.listRoles({ projectId }),
    enabled: projectId !== "",
  });

  return (
    <FormField label={label}>
      {(controlProps) => (
        <Select
          {...controlProps}
          options={(rolesData?.roles ?? []).map((role) => ({ value: role.roleId, label: role.name || role.roleId }))}
          value={value}
          onValueChange={onChange}
          placeholder={t("principalSelect.placeholder")}
        />
      )}
    </FormField>
  );
}
