import { getErrorMessage, type OperatorApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import {
  Button,
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  FormField,
  Select,
  Textarea,
  useToast,
} from "@minerva/ui";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { QUEUE_QUERY_KEY } from "./query-keys";

interface SubmitAccessRequestDialogProps {
  apiClients: OperatorApiClients;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

export function SubmitAccessRequestDialog({
  apiClients,
  open,
  onOpenChange,
}: SubmitAccessRequestDialogProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const [projectId, setProjectId] = useState("");
  const [roleId, setRoleId] = useState("");
  const [reason, setReason] = useState("");
  const [error, setError] = useState("");

  const projectsQuery = useQuery({
    queryKey: ["projects"],
    queryFn: () => apiClients.projectAdmin.listProjects({}),
  });

  // Unscoped (no project_id): a project-scoped ListRoles call requires the
  // caller to already hold iam.roles.read on that project, which is exactly
  // what an access request means the requester doesn't have yet (ADR-0023's
  // chicken-and-egg problem). Unscoped returns just the global
  // basic/predefined roles and needs no permission check - custom
  // per-project roles are intentionally not requestable through this form.
  const rolesQuery = useQuery({
    queryKey: ["roles"],
    queryFn: () => apiClients.iamAdmin.listRoles({}),
  });

  const createMutation = useMutation({
    mutationFn: async () =>
      await apiClients.iamPlatformAdmin.createAccessRequest({ projectId, requestedRoleId: roleId, reason }),
    onSuccess: () => {
      onOpenChange(false);
      toast({ title: t("operatorAccessRequests.submitted") });
      void queryClient.invalidateQueries({ queryKey: QUEUE_QUERY_KEY });
    },
    onError: (err) => setError(getErrorMessage(err, t("operatorAccessRequests.submitFailed"))),
  });

  const handleOpenChange = (next: boolean): void => {
    onOpenChange(next);
    if (next) {
      setProjectId("");
      setRoleId("");
      setReason("");
      setError("");
    }
  };

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent aria-describedby={undefined}>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            setError("");
            // mutate() (not mutateAsync()): a rejection surfaces only via onError.
            createMutation.mutate();
          }}
          className="grid gap-4"
        >
          <DialogHeader>
            <DialogTitle>{t("operatorAccessRequests.submitTitle")}</DialogTitle>
          </DialogHeader>
          <FormField label={t("operatorAccessRequests.projectLabel")}>
            {(controlProps) => (
              <Select
                {...controlProps}
                options={(projectsQuery.data?.projects ?? []).map((project) => ({
                  value: project.projectId,
                  label: `${project.name} (${project.projectId})`,
                }))}
                value={projectId}
                onValueChange={setProjectId}
                placeholder={t("operatorAccessRequests.projectPlaceholder")}
              />
            )}
          </FormField>
          <FormField label={t("operatorAccessRequests.roleLabel")}>
            {(controlProps) => (
              <Select
                {...controlProps}
                options={(rolesQuery.data?.roles ?? []).map((role) => ({
                  value: role.roleId,
                  label: role.name || role.roleId,
                }))}
                value={roleId}
                onValueChange={setRoleId}
                placeholder={t("operatorAccessRequests.rolePlaceholder")}
              />
            )}
          </FormField>
          <FormField label={t("operatorAccessRequests.reasonLabel")}>
            {(controlProps) => (
              <Textarea
                {...controlProps}
                value={reason}
                onChange={(e) => setReason(e.target.value)}
                placeholder={t("operatorAccessRequests.reasonPlaceholder")}
              />
            )}
          </FormField>
          {error ? (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          ) : null}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="outline" onClick={() => handleOpenChange(false)}>
              {t("common.cancel")}
            </Button>
            <Button type="submit" disabled={!projectId || !roleId || !reason.trim() || createMutation.isPending}>
              {t("operatorAccessRequests.submit")}
            </Button>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}
