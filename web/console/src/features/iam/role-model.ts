import { RoleType } from "@minerva/api-client";

export interface RoleRow {
  roleId: string;
  name: string;
  type: number;
  permissionKeys: readonly string[];
  etag: string;
}

export const rolesQueryKey = (projectId: string) => ["roles", projectId] as const;

const ROLE_TYPE_KEYS: Record<number, string> = {
  [RoleType.BASIC]: "roles.typeBasic",
  [RoleType.PREDEFINED]: "roles.typePredefined",
  [RoleType.CUSTOM]: "roles.typeCustom",
};

export function roleTypeKey(type: number): string {
  return ROLE_TYPE_KEYS[type] ?? "roles.typeBasic";
}

/** Only custom roles are editable; basic and predefined ones are fixed by the platform. */
export function isCustomRole(role: RoleRow): boolean {
  return role.type === RoleType.CUSTOM;
}
