import { getErrorMessage, type IdentityProvider, type OperatorApiClients } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import {
  Button,
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  FormField,
  Input,
  Select,
  useToast,
} from "@minerva/ui";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { IDENTITY_PROVIDERS_QUERY_KEY } from "./query-keys";

type ProviderType = "oidc" | "github";

interface ProviderDialogProps {
  apiClients: OperatorApiClients;
  open: boolean;
  /** When set the dialog edits this provider (id and type are immutable). */
  editing: IdentityProvider | null;
  onOpenChange: (open: boolean) => void;
}

const TYPE_OPTIONS = [
  { value: "oidc", label: "oidc" },
  { value: "github", label: "github" },
];

/**
 * Create/update an identity provider (ADR-0120). client_secret is write-only:
 * the form starts with it empty, and on edit an empty value keeps the stored
 * secret. The form lives inside DialogContent, which Radix unmounts on close,
 * so a typed secret never outlives the dialog.
 */
export function ProviderDialog({ apiClients, open, editing, onOpenChange }: ProviderDialogProps): React.ReactElement {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent aria-describedby={undefined}>
        <ProviderForm apiClients={apiClients} editing={editing} onClose={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  );
}

function ProviderForm({
  apiClients,
  editing,
  onClose,
}: {
  apiClients: OperatorApiClients;
  editing: IdentityProvider | null;
  onClose: () => void;
}): React.ReactElement {
  const { t } = useTranslation();
  const { toast } = useToast();
  const queryClient = useQueryClient();
  const [id, setId] = useState(editing?.identityProviderId ?? "");
  const [type, setType] = useState<ProviderType>(editing?.type === "github" ? "github" : "oidc");
  const [displayName, setDisplayName] = useState(editing?.displayName ?? "");
  const [issuer, setIssuer] = useState(editing?.issuer ?? "");
  const [baseUrl, setBaseUrl] = useState(editing?.baseUrl ?? "");
  const [clientId, setClientId] = useState(editing?.clientId ?? "");
  const [clientSecret, setClientSecret] = useState("");
  const [scopesText, setScopesText] = useState((editing?.scopes ?? []).join(" "));
  const [error, setError] = useState("");

  const saveMutation = useMutation({
    mutationFn: async () => {
      const fields = {
        identityProviderId: id,
        displayName,
        issuer: type === "oidc" ? issuer : "",
        baseUrl: type === "github" ? baseUrl : "",
        clientId,
        clientSecret,
        scopes: scopesText.split(/[\s,]+/).filter(Boolean),
      };
      if (editing) {
        // A blank secret is left out of the mask so the server keeps the stored one.
        const { identityProviderId, ...resource } = fields;
        const paths = ["display_name", "issuer", "base_url", "client_id", "scopes"];
        if (clientSecret) paths.push("client_secret");
        await apiClients.iamPlatformAdmin.updateIdentityProvider({
          identityProviderId,
          resource: { ...resource, etag: editing.etag },
          updateMask: { paths },
        });
        return;
      }
      await apiClients.iamPlatformAdmin.createIdentityProvider({ ...fields, type, enabled: true });
    },
    onSuccess: () => {
      onClose();
      toast({ title: t(editing ? "identityProviders.saved" : "identityProviders.created") });
      void queryClient.invalidateQueries({ queryKey: IDENTITY_PROVIDERS_QUERY_KEY });
    },
    onError: (err) => setError(getErrorMessage(err, t("identityProviders.saveFailed"))),
    // The secret never lingers in component state after a submit attempt.
    onSettled: () => setClientSecret(""),
  });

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
        <DialogTitle>
          {editing
            ? t("identityProviders.editTitle", { id: editing.identityProviderId })
            : t("identityProviders.addTitle")}
        </DialogTitle>
      </DialogHeader>
      <FormField label={t("identityProviders.idLabel")}>
        {(controlProps) => (
          <Input
            {...controlProps}
            value={id}
            disabled={editing !== null}
            autoComplete="off"
            placeholder={t("identityProviders.idPlaceholder")}
            onChange={(e) => setId(e.target.value)}
          />
        )}
      </FormField>
      <FormField label={t("identityProviders.typeLabel")}>
        {(controlProps) => (
          <Select
            {...controlProps}
            options={TYPE_OPTIONS}
            value={type}
            disabled={editing !== null}
            onValueChange={(value) => setType(value === "github" ? "github" : "oidc")}
          />
        )}
      </FormField>
      <FormField label={t("identityProviders.displayNameLabel")}>
        {(controlProps) => (
          <Input
            {...controlProps}
            value={displayName}
            autoComplete="off"
            onChange={(e) => setDisplayName(e.target.value)}
          />
        )}
      </FormField>
      {type === "oidc" ? (
        <FormField label={t("identityProviders.issuerLabel")}>
          {(controlProps) => (
            <Input
              {...controlProps}
              value={issuer}
              autoComplete="off"
              placeholder={t("identityProviders.issuerPlaceholder")}
              onChange={(e) => setIssuer(e.target.value)}
            />
          )}
        </FormField>
      ) : (
        <FormField label={t("identityProviders.baseUrlLabel")}>
          {(controlProps) => (
            <Input
              {...controlProps}
              value={baseUrl}
              autoComplete="off"
              placeholder={t("identityProviders.baseUrlPlaceholder")}
              onChange={(e) => setBaseUrl(e.target.value)}
            />
          )}
        </FormField>
      )}
      <FormField label={t("identityProviders.clientIdLabel")}>
        {(controlProps) => (
          <Input {...controlProps} value={clientId} autoComplete="off" onChange={(e) => setClientId(e.target.value)} />
        )}
      </FormField>
      <FormField label={t("identityProviders.clientSecretLabel")}>
        {(controlProps) => (
          <Input
            {...controlProps}
            type="password"
            value={clientSecret}
            autoComplete="off"
            placeholder={editing ? t("identityProviders.clientSecretKeepPlaceholder") : undefined}
            onChange={(e) => setClientSecret(e.target.value)}
          />
        )}
      </FormField>
      <FormField label={t("identityProviders.scopesLabel")}>
        {(controlProps) => (
          <Input
            {...controlProps}
            value={scopesText}
            autoComplete="off"
            placeholder={t("identityProviders.scopesPlaceholder")}
            onChange={(e) => setScopesText(e.target.value)}
          />
        )}
      </FormField>
      {error ? (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      ) : null}
      <div className="flex justify-end gap-2">
        <Button type="button" variant="outline" onClick={onClose}>
          {t("common.cancel")}
        </Button>
        <Button type="submit" disabled={saveMutation.isPending}>
          {editing ? t("identityProviders.save") : t("common.create")}
        </Button>
      </div>
    </form>
  );
}
