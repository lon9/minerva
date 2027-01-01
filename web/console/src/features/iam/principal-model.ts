import { PrincipalType } from "@minerva/api-client";

const TYPE_KEYS: Record<number, string> = {
  [PrincipalType.USER]: "user",
  [PrincipalType.SERVICE_ACCOUNT]: "serviceAccount",
  [PrincipalType.GROUP]: "group",
  [PrincipalType.PROJECT_AGENT]: "projectAgent",
};

/** i18n key (under `principalSelect.`) naming a principal type. */
export function principalTypeKey(type: number | undefined): string {
  return `principalSelect.${TYPE_KEYS[type ?? -1] ?? "user"}`;
}

export const PRINCIPAL_TYPES: readonly PrincipalType[] = [
  PrincipalType.USER,
  PrincipalType.SERVICE_ACCOUNT,
  PrincipalType.GROUP,
];

/**
 * Principal types a role binding can name. A project agent is the identity the
 * platform derives for a Project's workloads (e.g. a kubelet pulling an image);
 * binding it in another Project is how that Project shares a resource. It has
 * no credentials and cannot be a group member, so PRINCIPAL_TYPES omits it.
 */
export const ROLE_BINDING_PRINCIPAL_TYPES: readonly PrincipalType[] = [...PRINCIPAL_TYPES, PrincipalType.PROJECT_AGENT];
