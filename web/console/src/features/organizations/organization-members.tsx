import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useQueryParam, useTableLabels } from "@minerva/shell";
import {
  Button,
  ConfirmDialog,
  DataTable,
  type DataTableColumn,
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  EmptyState,
  FormField,
  Input,
  PageHeader,
  Select,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { useCurrentOrganization } from "../../lib/current-organization-context";

interface OrganizationMembersProps {
  apiClients: ApiClients;
}

interface MemberRow {
  principalId: string;
  role: string;
}

const DEFAULT_ROLE = "member";

export function OrganizationMembers({ apiClients }: OrganizationMembersProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const { organizationId } = useCurrentOrganization();
  const queryClient = useQueryClient();
  const [query, setQuery] = useQueryParam("q");
  const [addOpen, setAddOpen] = useState(false);
  const [principalId, setPrincipalId] = useState("");
  const [role, setRole] = useState(DEFAULT_ROLE);
  const [addError, setAddError] = useState("");
  const [memberToRemove, setMemberToRemove] = useState<MemberRow | null>(null);
  const tableLabels = useTableLabels(t("orgMembers.filter"));

  const membersQuery = useQuery({
    queryKey: ["organization-members", organizationId],
    queryFn: async () => await apiClients.organizationAdmin.listMembers({ organizationId }),
  });
  const members: readonly MemberRow[] = membersQuery.data?.members ?? [];

  const invalidateMembers = (): void => {
    queryClient.invalidateQueries({ queryKey: ["organization-members", organizationId] });
  };

  // UI-side error handling only surfaces the server's decision; the
  // membership check in services/organization is the sole authorization
  // check (ADR-0058: self-contained membership, no IAM CheckPermission).
  const addMutation = useMutation({
    mutationFn: async () => await apiClients.organizationAdmin.addMember({ organizationId, principalId, role }),
    onSuccess: () => {
      setAddOpen(false);
      toast({ title: t("orgMembers.added") });
      invalidateMembers();
    },
    onError: (error) => setAddError(getErrorMessage(error, t("orgMembers.updateFailed"))),
  });

  const removeMutation = useMutation({
    mutationFn: async (member: MemberRow) =>
      await apiClients.organizationAdmin.removeMember({ organizationId, principalId: member.principalId }),
    onSuccess: () => {
      toast({ title: t("orgMembers.removed") });
      invalidateMembers();
    },
    onError: (error) => toast({ title: getErrorMessage(error, t("orgMembers.updateFailed")), variant: "destructive" }),
    onSettled: () => setMemberToRemove(null),
  });

  const handleAddOpenChange = (open: boolean): void => {
    setAddOpen(open);
    if (open) {
      setPrincipalId("");
      setRole(DEFAULT_ROLE);
      setAddError("");
    }
  };

  const handleAdd = (e: React.FormEvent): void => {
    e.preventDefault();
    setAddError("");
    addMutation.mutate();
  };

  const columns: readonly DataTableColumn<MemberRow>[] = [
    {
      id: "principalId",
      header: t("orgMembers.principalId"),
      cell: (row) => row.principalId,
      sortValue: (row) => row.principalId,
    },
    { id: "role", header: t("common.role"), cell: (row) => row.role, sortValue: (row) => row.role },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) => (
        <Button size="sm" variant="outline" onClick={() => setMemberToRemove(row)}>
          {t("common.remove")}
        </Button>
      ),
    },
  ];

  return (
    <div className="p-8">
      <PageHeader
        title={t("orgMembers.title")}
        description={t("orgMembers.description")}
        actions={<Button onClick={() => handleAddOpenChange(true)}>{t("orgMembers.add")}</Button>}
      />

      <Dialog open={addOpen} onOpenChange={handleAddOpenChange}>
        <DialogContent aria-describedby={undefined}>
          <form onSubmit={handleAdd} className="grid gap-4">
            <DialogHeader>
              <DialogTitle>{t("orgMembers.add")}</DialogTitle>
            </DialogHeader>
            <FormField label={t("orgMembers.principalId")} error={addError}>
              {(controlProps) => (
                <Input
                  {...controlProps}
                  value={principalId}
                  onChange={(e) => setPrincipalId(e.target.value)}
                  placeholder={t("orgMembers.principalPlaceholder")}
                  autoComplete="off"
                />
              )}
            </FormField>
            <FormField label={t("common.role")}>
              {({ id }) => (
                <Select
                  id={id}
                  value={role}
                  onValueChange={setRole}
                  options={[
                    { value: "member", label: t("orgMembers.roleMember") },
                    { value: "owner", label: t("orgMembers.roleOwner") },
                  ]}
                />
              )}
            </FormField>
            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" onClick={() => handleAddOpenChange(false)}>
                {t("common.cancel")}
              </Button>
              <Button type="submit" disabled={!principalId || addMutation.isPending}>
                {t("common.add")}
              </Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={memberToRemove !== null}
        onOpenChange={(open) => {
          if (!open) setMemberToRemove(null);
        }}
        title={t("orgMembers.removeTitle")}
        description={t("orgMembers.removeDescription", { principalId: memberToRemove?.principalId })}
        confirmLabel={t("common.remove")}
        cancelLabel={t("common.cancel")}
        pending={removeMutation.isPending}
        onConfirm={() => memberToRemove && removeMutation.mutate(memberToRemove)}
      />

      {membersQuery.isError ? (
        <LoadError
          title={t("orgMembers.loadFailed")}
          error={membersQuery.error}
          onRetry={() => membersQuery.refetch()}
        />
      ) : (
        <DataTable
          columns={columns}
          data={members}
          getRowId={(row) => row.principalId}
          labels={tableLabels}
          filterText={(row) => `${row.principalId} ${row.role}`}
          query={query}
          onQueryChange={setQuery}
          loading={membersQuery.isPending}
          emptyState={<EmptyState title={t("orgMembers.empty")} />}
        />
      )}
    </div>
  );
}
