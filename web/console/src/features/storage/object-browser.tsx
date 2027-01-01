import { getErrorMessage } from "@minerva/api-client";
import { currentLocale, formatDateTime, useTranslation } from "@minerva/i18n";
import { LoadError, useQueryParam, useTableLabels } from "@minerva/shell";
import {
  Button,
  ConfirmDialog,
  DataTable,
  type DataTableColumn,
  EmptyState,
  FormField,
  PageHeader,
  useToast,
} from "@minerva/ui";
import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { Link, useParams } from "react-router-dom";
import { useCurrentProject } from "../../lib/current-project-context";
import { useScopePaths } from "../../lib/routing/scope-paths";
import type { BucketObjectStore } from "../../lib/storage-s3";
import { bucketFolderPath, bucketPath, prefixFromSplat } from "./object-path";

export type ObjectStore = Pick<BucketObjectStore, "list" | "downloadUrl" | "upload" | "remove">;

interface ObjectBrowserProps {
  bucketName: string;
  store: ObjectStore;
}

type Row =
  | { kind: "folder"; id: string; name: string; prefix: string }
  | { kind: "object"; id: string; name: string; key: string; size: number; lastModified?: Date };

const SIZE_UNITS = ["B", "KiB", "MiB", "GiB", "TiB"];

function formatSize(bytes: number): string {
  let value = bytes;
  let unit = 0;
  while (value >= 1024 && unit < SIZE_UNITS.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return unit === 0 ? `${value} B` : `${value.toFixed(1)} ${SIZE_UNITS[unit]}`;
}

// breadcrumbs turns "a/b/" into the prefixes of each level: ["a/", "a/b/"].
function breadcrumbs(prefix: string): { label: string; prefix: string }[] {
  const parts = prefix.split("/").filter((part) => part !== "");
  return parts.map((part, i) => ({ label: part, prefix: `${parts.slice(0, i + 1).join("/")}/` }));
}

// ObjectBrowser resets its progress and filter state whenever the project or
// bucket changes: stale state would otherwise survive into a bucket the user
// never opened. The folder itself lives in the URL.
export function ObjectBrowser(props: ObjectBrowserProps): React.ReactElement {
  const { projectId } = useCurrentProject();
  return <ObjectBrowserView key={`${projectId}/${props.bucketName}`} {...props} />;
}

function ObjectBrowserView({ bucketName, store }: ObjectBrowserProps): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const paths = useScopePaths();
  const prefix = prefixFromSplat(useParams()["*"]);
  const [query, setQuery] = useQueryParam("q");
  const [keyToDelete, setKeyToDelete] = useState<string | null>(null);
  const [uploadProgress, setUploadProgress] = useState<Record<string, number>>({});
  const { projectId } = useCurrentProject();
  const queryClient = useQueryClient();
  const tableLabels = useTableLabels(t("storage.browser.filter"));
  const folderLink = (folderPrefix: string): string =>
    paths.project(`storage/${bucketFolderPath(bucketName, folderPrefix)}`);

  const listing = useInfiniteQuery({
    queryKey: ["objects", projectId, bucketName, prefix],
    queryFn: async ({ pageParam }) => await store.list(prefix, pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.nextToken,
  });
  const pages = listing.data?.pages ?? [];
  const rows: readonly Row[] = [
    ...pages.flatMap((p) =>
      p.folders.map(
        (folder): Row => ({ kind: "folder", id: folder, name: folder.slice(prefix.length), prefix: folder }),
      ),
    ),
    ...pages.flatMap((p) =>
      p.objects.map(
        (object): Row => ({
          kind: "object",
          id: object.key,
          name: object.key.slice(prefix.length),
          key: object.key,
          size: object.size,
          lastModified: object.lastModified,
        }),
      ),
    ),
  ];

  const refresh = async (): Promise<void> => {
    await queryClient.invalidateQueries({ queryKey: ["objects", projectId, bucketName] });
  };

  const deleteMutation = useMutation({
    mutationFn: async (key: string) => await store.remove(key),
    onSuccess: async () => {
      setKeyToDelete(null);
      toast({ title: t("storage.browser.deleted") });
      await refresh();
    },
    onError: (error) => {
      setKeyToDelete(null);
      toast({ title: getErrorMessage(error, t("storage.browser.deleteFailed")), variant: "destructive" });
    },
  });

  const handleDownload = async (key: string): Promise<void> => {
    try {
      const anchor = document.createElement("a");
      anchor.href = await store.downloadUrl(key);
      anchor.rel = "noopener";
      anchor.click();
    } catch (error) {
      toast({ title: getErrorMessage(error, t("storage.browser.downloadFailed")), variant: "destructive" });
    }
  };

  const handleUpload = async (files: FileList | null): Promise<void> => {
    if (!files || files.length === 0) return;
    const failures: string[] = [];
    for (const file of Array.from(files)) {
      const key = `${prefix}${file.name}`;
      try {
        await store.upload(key, file, (loaded, total) =>
          setUploadProgress((current) => ({ ...current, [key]: total > 0 ? Math.round((loaded / total) * 100) : 0 })),
        );
      } catch (error) {
        failures.push(`${file.name}: ${getErrorMessage(error, t("storage.browser.uploadFailed"))}`);
      } finally {
        setUploadProgress(({ [key]: _done, ...rest }) => rest);
      }
    }
    if (failures.length > 0) {
      toast({ title: failures.join("; "), variant: "destructive" });
    } else {
      toast({ title: t("storage.browser.uploadedCount", { count: files.length }) });
    }
    await refresh();
  };

  const columns: readonly DataTableColumn<Row>[] = [
    {
      id: "name",
      header: t("storage.browser.columns.name"),
      sortValue: (row) => row.name,
      cell: (row) =>
        row.kind === "folder" ? (
          <Link to={folderLink(row.prefix)} className="underline-offset-4 hover:underline">
            {row.name}
          </Link>
        ) : (
          row.name
        ),
    },
    {
      id: "size",
      header: t("storage.browser.columns.size"),
      cell: (row) => (row.kind === "object" ? formatSize(row.size) : ""),
    },
    {
      id: "modified",
      header: t("storage.browser.columns.modified"),
      cell: (row) =>
        row.kind === "object" ? (row.lastModified ? formatDateTime(row.lastModified, currentLocale()) : "") : "",
    },
    {
      id: "actions",
      header: t("common.actions"),
      cell: (row) =>
        row.kind === "object" ? (
          <div className="flex gap-2">
            <Button
              size="sm"
              variant="outline"
              aria-label={t("storage.browser.downloadObject", { name: row.name })}
              onClick={() => void handleDownload(row.key)}
            >
              {t("storage.browser.download")}
            </Button>
            <Button
              size="sm"
              variant="destructive"
              aria-label={t("storage.browser.deleteObject", { name: row.name })}
              disabled={deleteMutation.isPending}
              onClick={() => setKeyToDelete(row.key)}
            >
              {t("storage.browser.delete")}
            </Button>
          </div>
        ) : null,
    },
  ];

  const crumbs = breadcrumbs(prefix);
  const uploading = Object.entries(uploadProgress);

  return (
    <div className="p-8">
      <PageHeader
        breadcrumbs={
          <Link to={paths.project("storage")} className="text-sm text-muted-foreground hover:text-foreground">
            ← {t("storage.browser.back")}
          </Link>
        }
        title={bucketName}
      />

      <nav aria-label={t("storage.browser.folderNav")} className="mb-4 flex flex-wrap items-center gap-1 text-sm">
        {crumbs.length === 0 ? (
          <span aria-current="page">{t("storage.browser.root")}</span>
        ) : (
          <Link to={paths.project(`storage/${bucketPath(bucketName)}`)} className="underline-offset-4 hover:underline">
            {t("storage.browser.root")}
          </Link>
        )}
        {crumbs.map((crumb, i) => (
          <React.Fragment key={crumb.prefix}>
            <span aria-hidden="true">/</span>
            {i === crumbs.length - 1 ? (
              <span aria-current="page">{crumb.label}</span>
            ) : (
              <Link to={folderLink(crumb.prefix)} className="underline-offset-4 hover:underline">
                {crumb.label}
              </Link>
            )}
          </React.Fragment>
        ))}
      </nav>

      <div className="mb-6">
        <FormField
          label={t("storage.browser.uploadTo", { where: prefix === "" ? t("storage.browser.bucketRoot") : prefix })}
        >
          {(controlProps) => (
            <input
              {...controlProps}
              type="file"
              multiple
              onChange={(e) => {
                const input = e.currentTarget;
                void handleUpload(input.files).finally(() => {
                  input.value = "";
                });
              }}
            />
          )}
        </FormField>
        {uploading.map(([key, percent]) => (
          <div key={key} role="status" className="text-sm text-muted-foreground">
            {t("storage.browser.uploading", { key, percent })}
          </div>
        ))}
      </div>

      <ConfirmDialog
        open={keyToDelete !== null}
        onOpenChange={(open) => {
          if (!open) setKeyToDelete(null);
        }}
        title={t("storage.browser.deleteTitle")}
        description={t("storage.browser.deleteDescription", { key: keyToDelete })}
        confirmLabel={t("storage.browser.deleteConfirm")}
        cancelLabel={t("common.cancel")}
        pending={deleteMutation.isPending}
        onConfirm={() => keyToDelete !== null && deleteMutation.mutate(keyToDelete)}
      />

      {listing.isError ? (
        <LoadError title={t("storage.browser.loadFailed")} error={listing.error} onRetry={() => listing.refetch()} />
      ) : (
        <>
          <DataTable
            columns={columns}
            data={rows}
            getRowId={(row) => row.id}
            labels={tableLabels}
            filterText={(row) => row.name}
            query={query}
            onQueryChange={setQuery}
            loading={listing.isPending}
            emptyState={
              <EmptyState title={t("storage.browser.empty")} description={t("storage.browser.emptyDescription")} />
            }
          />
          {listing.hasNextPage && (
            <div className="mt-4">
              <Button
                variant="outline"
                disabled={listing.isFetchingNextPage}
                onClick={() => void listing.fetchNextPage()}
              >
                {t("storage.browser.loadMore")}
              </Button>
            </div>
          )}
        </>
      )}
    </div>
  );
}
