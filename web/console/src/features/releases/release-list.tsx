import type { ApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { LoadError, useQueryParam } from "@minerva/shell";
import {
  Button,
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  EmptyState,
  FormField,
  PageHeader,
  Select,
  useToast,
} from "@minerva/ui";
import { useQuery } from "@tanstack/react-query";
import React, { useState } from "react";
import { useCurrentProject } from "../../lib/current-project-context";
import { HostnameLink } from "../../lib/hostname-link";
import { ReleaseCreateForm } from "./release-create-form";
import { ReleaseTable } from "./release-table";

// ?app= carries an Application id; without one (or with an id that is gone) every Application is listed.
const ALL_APPLICATIONS = "all";

interface ReleaseListProps {
  apiClients: ApiClients;
}

export function ReleaseList({ apiClients }: ReleaseListProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const { projectId, environmentId } = useCurrentProject();
  const [requestedApplicationId, setRequestedApplicationId] = useQueryParam("app");
  const [createOpen, setCreateOpen] = useState(false);
  const [createApplicationId, setCreateApplicationId] = useState("");

  const applicationsQuery = useQuery({
    queryKey: ["applications", projectId, environmentId],
    queryFn: async () => await apiClients.applicationAdmin.listApplications({ projectId, environmentId }),
  });
  const applications = applicationsQuery.data?.applications ?? [];
  // The URL may name an application that was deleted or belongs to another Environment.
  const selectedApplication = applications.find((app) => app.applicationId === requestedApplicationId);
  const listedApplications = selectedApplication ? [selectedApplication] : applications;
  // A release belongs to one application: the chosen one, else the first until the dialog's own picker says otherwise.
  const releaseApplicationId =
    applications.find((app) => app.applicationId === createApplicationId)?.applicationId ??
    selectedApplication?.applicationId ??
    applications[0]?.applicationId ??
    "";
  const openCreateDialog = (): void => {
    setCreateApplicationId(selectedApplication?.applicationId ?? "");
    setCreateOpen(true);
  };

  const hasNoApplications = applicationsQuery.isSuccess && applications.length === 0;

  return (
    <div className="p-8">
      <PageHeader
        title={t("releases.title")}
        description={t("releases.description")}
        actions={
          <Button disabled={applications.length === 0} onClick={openCreateDialog}>
            {t("releases.create")}
          </Button>
        }
      />

      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent
          aria-describedby={undefined}
          closeLabel={t("common.close")}
          className="max-h-[90vh] max-w-xl overflow-y-auto"
        >
          <DialogHeader>
            <DialogTitle>{t("releases.create")}</DialogTitle>
          </DialogHeader>
          {releaseApplicationId !== "" && (
            <div className="mt-4 grid gap-4">
              <FormField label={t("releases.application")}>
                {(controlProps) => (
                  <Select
                    {...controlProps}
                    options={applications.map((app) => ({ value: app.applicationId, label: app.displayName }))}
                    value={releaseApplicationId}
                    onValueChange={setCreateApplicationId}
                  />
                )}
              </FormField>
              <ReleaseCreateForm
                key={releaseApplicationId}
                apiClients={apiClients}
                projectId={projectId}
                environmentId={environmentId}
                applicationId={releaseApplicationId}
                onCreated={() => {
                  setCreateOpen(false);
                  toast({ title: t("releases.created") });
                }}
              />
            </div>
          )}
        </DialogContent>
      </Dialog>

      {applicationsQuery.isError ? (
        <LoadError
          title={t("releases.loadFailed")}
          error={applicationsQuery.error}
          onRetry={() => applicationsQuery.refetch()}
        />
      ) : hasNoApplications ? (
        <EmptyState title={t("releases.noApplications")} description={t("releases.noApplicationsDescription")} />
      ) : (
        <>
          <div className="mb-4 flex flex-wrap items-end gap-6">
            <div className="w-full max-w-xs">
              <FormField label={t("releases.application")}>
                {(controlProps) => (
                  <Select
                    {...controlProps}
                    options={[
                      { value: ALL_APPLICATIONS, label: t("releases.allApplications") },
                      ...applications.map((app) => ({ value: app.applicationId, label: app.displayName })),
                    ]}
                    value={selectedApplication?.applicationId ?? ALL_APPLICATIONS}
                    onValueChange={(value) => setRequestedApplicationId(value === ALL_APPLICATIONS ? "" : value)}
                  />
                )}
              </FormField>
            </div>
            {selectedApplication?.hostname && (
              <p className="pb-2 text-sm">
                {t("releases.url")}: <HostnameLink hostname={selectedApplication.hostname} />
              </p>
            )}
          </div>

          <ReleaseTable
            apiClients={apiClients}
            applications={listedApplications}
            showApplication={listedApplications.length > 1}
            parentLoading={applicationsQuery.isPending}
          />
        </>
      )}
    </div>
  );
}
