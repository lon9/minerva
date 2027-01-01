import type { AiCredential, OperatorApiClients } from "@minerva/api-client";
import { AiCredentialForm as SharedAiCredentialForm } from "@minerva/shell";
import { useQueryClient } from "@tanstack/react-query";
import React, { useState } from "react";
import { AI_OPERATOR_QUERY_KEY } from "./query-keys";

interface AiCredentialFormProps {
  apiClients: OperatorApiClients;
  /** The credential being edited; omitted to register the first one. */
  existing?: AiCredential;
  onDone: () => void;
}

export function AiCredentialForm({ apiClients, existing, onDone }: AiCredentialFormProps): React.ReactElement {
  const queryClient = useQueryClient();
  // The etag of the values the form opened with: a refetch while editing must not refresh it.
  const [etag] = useState(existing?.etag ?? "");
  return (
    <SharedAiCredentialForm
      existing={existing}
      onDone={onDone}
      onSave={async ({ provider, baseUrl, apiKey, fastModel, smartModel }) => {
        if (existing) {
          await apiClients.aiOperator.updateOperatorAiCredential({
            aiCredentialId: existing.aiCredentialId,
            resource: { baseUrl, apiKey, fastModel, smartModel, etag },
            // A blank key is left out of the mask so the server keeps the stored one.
            updateMask: { paths: ["base_url", "fast_model", "smart_model", ...(apiKey ? ["api_key"] : [])] },
          });
        } else {
          await apiClients.aiOperator.createOperatorAiCredential({ provider, baseUrl, apiKey, fastModel, smartModel });
        }
        await queryClient.invalidateQueries({ queryKey: AI_OPERATOR_QUERY_KEY });
      }}
    />
  );
}
