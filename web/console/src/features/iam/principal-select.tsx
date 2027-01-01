import { type ApiClients, PrincipalType } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { FormField, Input, Select } from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React from "react";
import { useOrganizationUsers } from "./use-organization-users";

interface PrincipalSelectProps {
  apiClients: ApiClients;
  projectId: string;
  principalType: PrincipalType;
  value: string;
  onChange: (principalId: string) => void;
  label: string;
}

interface PrincipalOption {
  id: string;
  label: string;
}

async function fetchProjectPrincipalOptions(
  apiClients: ApiClients,
  projectId: string,
  principalType: PrincipalType,
): Promise<PrincipalOption[]> {
  if (principalType === PrincipalType.SERVICE_ACCOUNT) {
    const res = await apiClients.iamAdmin.listServiceAccounts({ projectId });
    return res.serviceAccounts.map((sa) => ({ id: sa.serviceAccountId, label: sa.name }));
  }
  const res = await apiClients.iamAdmin.listGroups({ projectId });
  return res.groups.map((group) => ({ id: group.groupId, label: group.name }));
}

export function PrincipalSelect({
  apiClients,
  projectId,
  principalType,
  value,
  onChange,
  label,
}: PrincipalSelectProps): React.ReactElement {
  const { t } = useTranslation();
  const isUser = principalType === PrincipalType.USER;
  const isProjectAgent = principalType === PrincipalType.PROJECT_AGENT;

  // Users come from the selected Organization's members; service accounts and
  // groups belong to the selected Project.
  const { users: organizationUsers } = useOrganizationUsers(apiClients);
  const { data: projectOptions } = useQuery({
    queryKey: ["principal-options", projectId, principalType],
    queryFn: () => fetchProjectPrincipalOptions(apiClients, projectId, principalType),
    enabled: !isUser && !isProjectAgent && projectId !== "",
  });
  const options: PrincipalOption[] = isUser
    ? organizationUsers.map((user) => ({ id: user.id, label: user.email }))
    : (projectOptions ?? []);

  // A selected id that is not among the options is one typed into the
  // outside-the-organization field; deriving both controls from `value` keeps
  // them in step when the parent clears it.
  const isListed = options.some((option) => option.id === value);

  // A project agent is named by its Project's id, which is not listable from
  // here (the Project is typically another one being shared with).
  if (isProjectAgent) {
    return (
      <FormField label={t("principalSelect.projectAgentId")}>
        {(controlProps) => (
          <Input
            {...controlProps}
            value={value}
            onChange={(e) => onChange(e.target.value.trim())}
            placeholder={t("principalSelect.projectAgentIdPlaceholder")}
            autoComplete="off"
          />
        )}
      </FormField>
    );
  }

  return (
    <>
      <FormField label={label}>
        {(controlProps) => (
          <Select
            {...controlProps}
            options={options.map((option) => ({ value: option.id, label: option.label || option.id }))}
            value={isListed ? value : ""}
            onValueChange={onChange}
            placeholder={t("principalSelect.placeholder")}
          />
        )}
      </FormField>
      {isUser && (
        <FormField label={t("principalSelect.outsideOrganization")}>
          {(controlProps) => (
            <Input
              {...controlProps}
              value={isListed ? "" : value}
              onChange={(e) => onChange(e.target.value.trim())}
              placeholder={t("principalSelect.outsideOrganizationPlaceholder")}
              autoComplete="off"
            />
          )}
        </FormField>
      )}
    </>
  );
}
