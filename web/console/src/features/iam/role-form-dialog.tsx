import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { Button, Dialog, DialogContent, DialogHeader, DialogTitle, FormField, Input, useToast } from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useMemo, useState } from "react";
import { type RoleRow, rolesQueryKey } from "./role-model";

interface RoleFormDialogProps {
  apiClients: ApiClients;
  projectId: string;
  /** The role being edited, or null to create a new one. */
  role: RoleRow | null;
  onClose: () => void;
}

function RoleForm({ apiClients, projectId, role, onClose }: RoleFormDialogProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const [name, setName] = useState(role?.name ?? "");
  const [selectedKeys, setSelectedKeys] = useState<readonly string[]>(role?.permissionKeys ?? []);
  const [permissionSearch, setPermissionSearch] = useState("");
  const [error, setError] = useState("");

  const permissionsQuery = useQuery({
    queryKey: ["permissions"],
    queryFn: async () => await apiClients.iamAdmin.listPermissions({}),
  });

  const groupedPermissions = useMemo(() => {
    const groups = new Map<string, string[]>();
    const search = permissionSearch.trim().toLowerCase();
    for (const permission of permissionsQuery.data?.permissions ?? []) {
      if (search && !permission.permissionKey.toLowerCase().includes(search)) continue;
      groups.set(permission.service, [...(groups.get(permission.service) ?? []), permission.permissionKey]);
    }
    return groups;
  }, [permissionsQuery.data, permissionSearch]);

  // UI-side error handling only surfaces the server's decision; CheckPermission
  // on the server is the sole authorization check (web-console-design.md 9章).
  const saveMutation = useMutation({
    mutationFn: async () => {
      const permissionKeys = [...selectedKeys];
      if (role)
        return await apiClients.iamAdmin.updateCustomRole({
          roleId: role.roleId,
          resource: { name: name.trim(), permissionKeys, etag: role.etag },
          updateMask: { paths: ["name", "permission_keys"] },
        });
      return await apiClients.iamAdmin.createCustomRole({ projectId, name: name.trim(), permissionKeys });
    },
    onSuccess: () => {
      toast({ title: t(role ? "roles.updated" : "roles.created") });
      void queryClient.invalidateQueries({ queryKey: rolesQueryKey(projectId) });
      onClose();
    },
    onError: (e) => setError(getErrorMessage(e, t("roles.saveFailed"))),
  });

  const togglePermission = (key: string): void => {
    setSelectedKeys((current) => (current.includes(key) ? current.filter((k) => k !== key) : [...current, key]));
  };

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        setError("");
        saveMutation.mutate();
      }}
      className="grid gap-4"
    >
      <DialogHeader>
        <DialogTitle>{t(role ? "roles.edit" : "roles.create")}</DialogTitle>
      </DialogHeader>
      <FormField label={t("roles.nameLabel")} error={error}>
        {(controlProps) => (
          <Input
            {...controlProps}
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder={t("roles.namePlaceholder")}
            autoComplete="off"
          />
        )}
      </FormField>
      <FormField label={t("roles.searchPermissions")}>
        {(controlProps) => (
          <Input
            {...controlProps}
            value={permissionSearch}
            onChange={(e) => setPermissionSearch(e.target.value)}
            placeholder={t("roles.searchPlaceholder")}
            autoComplete="off"
          />
        )}
      </FormField>
      <fieldset className="grid max-h-72 gap-3 overflow-y-auto rounded-md border p-3">
        <legend className="px-1 text-sm font-medium">{t("roles.permissionsLegend")}</legend>
        {Array.from(groupedPermissions.entries()).map(([service, keys]) => (
          <div key={service}>
            <h3 className="mb-1 text-sm font-semibold">{service}</h3>
            <div className="grid gap-1 pl-2">
              {keys.map((key) => (
                <label key={key} className="flex items-center gap-2 text-sm">
                  <input type="checkbox" checked={selectedKeys.includes(key)} onChange={() => togglePermission(key)} />
                  {key}
                </label>
              ))}
            </div>
          </div>
        ))}
        {groupedPermissions.size === 0 && (
          <p className="text-sm text-muted-foreground">{t("roles.noPermissionsMatch")}</p>
        )}
      </fieldset>
      <div className="flex justify-end gap-2">
        <Button type="button" variant="outline" onClick={onClose}>
          {t("common.cancel")}
        </Button>
        <Button type="submit" disabled={name.trim() === "" || saveMutation.isPending}>
          {t(role ? "roles.save" : "common.create")}
        </Button>
      </div>
    </form>
  );
}

/** Create/edit dialog for a custom role. The form mounts only while open, so each open starts from `role`. */
export function RoleFormDialog(props: RoleFormDialogProps & { open: boolean }): React.ReactElement {
  const { open, ...formProps } = props;
  return (
    <Dialog open={open} onOpenChange={(next) => !next && props.onClose()}>
      <DialogContent aria-describedby={undefined} className="max-h-[90vh] overflow-y-auto">
        <RoleForm {...formProps} />
      </DialogContent>
    </Dialog>
  );
}
