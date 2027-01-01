import { Code, ConnectError } from "@connectrpc/connect";
import { type ApiClients, getErrorMessage, PrincipalType } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, NotFoundPage, useTableLabels } from "@minerva/shell";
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
  PageHeader,
  Select,
  Skeleton,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { Link, Navigate, useLocation, useNavigate, useParams } from "react-router-dom";
import { ForbiddenPage, LoadFailedPage } from "../../app/scope/error-pages";
import { useCurrentProject } from "../../lib/current-project-context";
import { useScopePaths } from "../../lib/routing/scope-paths";
import { formatScopedParam, parseScopedParam } from "../../lib/routing/scoped-id";
import { SettingsSection } from "../../lib/settings-section";
import { groupMembersQueryKey, groupsQueryKey } from "./group-model";
import { PRINCIPAL_TYPES, principalTypeKey } from "./principal-model";
import { PrincipalSelect } from "./principal-select";
import { usePrincipalNames } from "./use-principal-names";

interface MemberRow {
  principalType: number;
  principalId: string;
}

function errorCode(error: unknown): Code | undefined {
  return error instanceof ConnectError ? error.code : undefined;
}

/** One Group and its members, resolved from the `<name>-<id>` URL segment (ADR-0124). */
export function GroupDetail({ apiClients }: { apiClients: ApiClients }): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const location = useLocation();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { group: param } = useParams();
  const { projectId } = useCurrentProject();
  const paths = useScopePaths();
  const groupId = parseScopedParam(param);
  const principalName = usePrincipalNames(apiClients, projectId);
  const tableLabels = useTableLabels(t("groups.membersTitle"));
  const [addOpen, setAddOpen] = useState(false);
  const [memberType, setMemberType] = useState<PrincipalType>(PrincipalType.USER);
  const [memberId, setMemberId] = useState("");
  const [addError, setAddError] = useState("");
  const [toRemove, setToRemove] = useState<MemberRow | null>(null);
  const [deleteOpen, setDeleteOpen] = useState(false);

  const groupQuery = useQuery({
    queryKey: ["group", projectId, groupId],
    queryFn: async () => await apiClients.iamAdmin.getGroup({ groupId: groupId as string }),
    enabled: groupId !== null,
  });
  const membersQuery = useQuery({
    queryKey: groupMembersQueryKey(groupId ?? ""),
    queryFn: async () => await apiClients.iamAdmin.listGroupMembers({ groupId: groupId as string }),
    enabled: groupId !== null,
  });
  const members: readonly MemberRow[] = membersQuery.data?.members ?? [];

  const refreshMembers = (): void => {
    void queryClient.invalidateQueries({ queryKey: groupMembersQueryKey(groupId ?? "") });
  };

  const addMutation = useMutation({
    mutationFn: async () =>
      await apiClients.iamAdmin.addGroupMember({
        groupId: groupId as string,
        member: { principalType: memberType, principalId: memberId },
      }),
    onSuccess: () => {
      setAddOpen(false);
      refreshMembers();
    },
    onError: (error) => setAddError(getErrorMessage(error, t("groups.addFailed"))),
  });

  const removeMutation = useMutation({
    mutationFn: async (member: MemberRow) =>
      await apiClients.iamAdmin.removeGroupMember({ groupId: groupId as string, member }),
    onSuccess: () => {
      toast({ title: t("groups.removed") });
      refreshMembers();
    },
    onError: (error) => toast({ title: getErrorMessage(error, t("groups.removeFailed")), variant: "destructive" }),
    onSettled: () => setToRemove(null),
  });

  const deleteMutation = useMutation({
    mutationFn: async () => await apiClients.iamAdmin.deleteGroup({ groupId: groupId as string }),
    onSuccess: () => {
      toast({ title: t("groups.deleted") });
      void queryClient.invalidateQueries({ queryKey: groupsQueryKey(projectId) });
      navigate(paths.project("iam/groups"));
    },
    onError: (error) => {
      setDeleteOpen(false);
      toast({ title: getErrorMessage(error, t("groups.deleteFailed")), variant: "destructive" });
    },
  });

  const handleAddOpenChange = (open: boolean): void => {
    setAddOpen(open);
    if (open) {
      setMemberType(PrincipalType.USER);
      setMemberId("");
      setAddError("");
    }
  };

  if (groupId === null) return <NotFoundPage />;
  if (groupQuery.isError) {
    const code = errorCode(groupQuery.error);
    if (code === Code.NotFound) return <NotFoundPage />;
    if (code === Code.PermissionDenied) return <ForbiddenPage />;
    return <LoadFailedPage onRetry={() => void groupQuery.refetch()} />;
  }
  const group = groupQuery.data;
  if (!group) return <Skeleton className="m-8 h-8 w-64" />;

  const canonical = formatScopedParam(group.name, group.groupId);
  if (param !== canonical) {
    const pathname = location.pathname
      .split("/")
      .map((segment) => (segment === param ? canonical : segment))
      .join("/");
    return <Navigate to={{ pathname, search: location.search, hash: location.hash }} replace />;
  }

  const columns: readonly DataTableColumn<MemberRow>[] = [
    {
      id: "type",
      header: t("groups.typeHeader"),
      sortValue: (row) => t(principalTypeKey(row.principalType)),
      cell: (row) => t(principalTypeKey(row.principalType)),
    },
    {
      id: "member",
      header: t("groups.memberHeader"),
      sortValue: (row) => principalName(row),
      cell: (row) => principalName(row),
    },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) => (
        <Button
          variant="destructive"
          size="sm"
          aria-label={t("groups.removeMember", { name: principalName(row) })}
          disabled={removeMutation.isPending}
          onClick={() => setToRemove(row)}
        >
          {t("common.remove")}
        </Button>
      ),
    },
  ];

  return (
    <div className="p-8">
      <PageHeader
        breadcrumbs={
          <Link to={paths.project("iam/groups")} className="text-sm text-muted-foreground hover:text-foreground">
            ← {t("groups.title")}
          </Link>
        }
        title={group.name}
        description={group.groupId}
      />
      <div className="grid gap-6">
        <SettingsSection title={t("groups.membersTitle")} description={t("groups.membersDescription")}>
          <div className="mb-4 flex justify-end">
            <Button onClick={() => handleAddOpenChange(true)}>{t("groups.addMember")}</Button>
          </div>
          {membersQuery.isError ? (
            <LoadError
              title={t("groups.membersLoadFailed")}
              error={membersQuery.error}
              onRetry={() => membersQuery.refetch()}
            />
          ) : (
            <DataTable
              columns={columns}
              data={members}
              getRowId={(row) => `${row.principalType}:${row.principalId}`}
              labels={tableLabels}
              loading={membersQuery.isPending}
              emptyState={
                <EmptyState title={t("groups.membersEmpty")} description={t("groups.membersEmptyDescription")} />
              }
            />
          )}
        </SettingsSection>
        <SettingsSection title={t("groups.danger.title")} description={t("groups.danger.description")}>
          <Button variant="destructive" onClick={() => setDeleteOpen(true)}>
            {t("groups.deleteConfirm")}
          </Button>
        </SettingsSection>
      </div>

      <Dialog open={addOpen} onOpenChange={handleAddOpenChange}>
        <DialogContent aria-describedby={undefined}>
          <form
            onSubmit={(e) => {
              e.preventDefault();
              setAddError("");
              addMutation.mutate();
            }}
            className="grid gap-4"
          >
            <DialogHeader>
              <DialogTitle>{t("groups.addMember")}</DialogTitle>
            </DialogHeader>
            <FormField label={t("groups.memberType")}>
              {(controlProps) => (
                <Select
                  {...controlProps}
                  options={PRINCIPAL_TYPES.map((type) => ({ value: String(type), label: t(principalTypeKey(type)) }))}
                  value={String(memberType)}
                  onValueChange={(next) => {
                    setMemberType(Number(next) as PrincipalType);
                    setMemberId("");
                  }}
                />
              )}
            </FormField>
            <PrincipalSelect
              apiClients={apiClients}
              projectId={projectId}
              principalType={memberType}
              value={memberId}
              onChange={setMemberId}
              label={t("groups.member")}
            />
            {addError ? (
              <p role="alert" className="text-sm text-destructive">
                {addError}
              </p>
            ) : null}
            <div className="flex justify-end gap-2">
              <Button type="button" variant="outline" onClick={() => handleAddOpenChange(false)}>
                {t("common.cancel")}
              </Button>
              <Button type="submit" disabled={memberId === "" || addMutation.isPending}>
                {t("common.add")}
              </Button>
            </div>
          </form>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={toRemove !== null}
        onOpenChange={(open) => {
          if (!open) setToRemove(null);
        }}
        title={t("groups.removeTitle")}
        description={t("groups.removeDescription", { name: toRemove ? principalName(toRemove) : "" })}
        confirmLabel={t("groups.removeConfirm")}
        cancelLabel={t("common.cancel")}
        pending={removeMutation.isPending}
        onConfirm={() => toRemove && removeMutation.mutate(toRemove)}
      />
      <ConfirmDialog
        open={deleteOpen}
        onOpenChange={setDeleteOpen}
        title={t("groups.deleteTitle")}
        description={t("groups.deleteDescription", { name: group.name })}
        confirmLabel={t("groups.deleteConfirm")}
        cancelLabel={t("common.cancel")}
        confirmText={group.name}
        typeToConfirmLabel={t("groups.typeToConfirm", { name: group.name })}
        pending={deleteMutation.isPending}
        onConfirm={() => deleteMutation.mutate()}
      />
    </div>
  );
}
