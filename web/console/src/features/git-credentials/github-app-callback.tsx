import { type ApiClients, getErrorMessage } from "@minerva/api-client";
import { useTranslation } from "@minerva/i18n";
import { PageHeader } from "@minerva/ui";
import React, { useEffect, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { GITHUB_APP_RETURN_KEY } from "./github-app-panel";

interface GitHubAppCallbackProps {
  apiClients: ApiClients;
}

/**
 * The Project the install was started for. The state is "<base64url JSON>.<signature>"
 * and its payload names the Project, so the page works when GitHub redirected back
 * without this tab having started the flow (Redirect on update). It is only read here;
 * the server verifies the signature and that the state was issued for this user and Project.
 */
export function projectFromState(state: string): string {
  try {
    const payload = state.split(".")[0].replace(/-/g, "+").replace(/_/g, "/");
    const parsed: unknown = JSON.parse(
      new TextDecoder().decode(Uint8Array.from(atob(payload), (c) => c.charCodeAt(0))),
    );
    const projectId = (parsed as { p?: unknown } | null)?.p;
    return typeof projectId === "string" ? projectId : "";
  } catch {
    return "";
  }
}

/** The scoped Git Credentials page the install started from; the console root when it is not known. */
function returnPath(): string {
  try {
    return window.sessionStorage.getItem(GITHUB_APP_RETURN_KEY) || "/";
  } catch {
    return "/";
  }
}

function forgetReturnPath(): void {
  try {
    window.sessionStorage.removeItem(GITHUB_APP_RETURN_KEY);
  } catch {
    // Nothing to clean up.
  }
}

/**
 * GitHub redirects here after the App is installed, with installation_id, code
 * and state. The link is completed with exactly those values; the server checks
 * that the state was issued to this user for this Project and that GitHub shows
 * this user as having access to the installation.
 */
export function GitHubAppCallback({ apiClients }: GitHubAppCallbackProps): React.ReactElement {
  const { t } = useTranslation();
  const [params] = useSearchParams();
  // Read once: forgetReturnPath() runs on success, before the user clicks the link.
  const [backTo] = useState(returnPath);
  const installationId = params.get("installation_id") ?? "";
  const code = params.get("code") ?? "";
  const state = params.get("state") ?? "";
  const projectId = projectFromState(state);
  const [status, setStatus] = useState<"working" | "done" | "error">("working");
  const [message, setMessage] = useState("");
  // The code is single-use, so React strict mode's double effect must not submit it twice.
  const started = useRef(false);

  const missing = projectId === "" || !/^\d+$/.test(installationId) || code === "" || state === "";

  useEffect(() => {
    if (missing || started.current) return;
    started.current = true;
    apiClients.githubAppAdmin
      .completeGitHubInstallation({ projectId, githubInstallationId: BigInt(installationId), code, state })
      .then((installation) => {
        forgetReturnPath();
        setMessage(t("gitCredentials.callback.connected", { account: installation.accountLogin }));
        setStatus("done");
      })
      .catch((err: unknown) => {
        setMessage(getErrorMessage(err, t("gitCredentials.callback.failed")));
        setStatus("error");
      });
  }, [apiClients, projectId, installationId, code, state, missing, t]);

  return (
    <div className="max-w-xl p-8">
      <PageHeader title={t("gitCredentials.callback.title")} />
      {missing ? (
        <p role="alert" className="text-sm text-destructive">
          {t("gitCredentials.callback.missing")}
        </p>
      ) : status === "working" ? (
        <p role="status">{t("gitCredentials.callback.connecting")}</p>
      ) : status === "done" ? (
        <p role="status">{message}</p>
      ) : (
        <p role="alert" className="text-sm text-destructive">
          {message}
        </p>
      )}
      <p className="mt-6">
        <Link to={backTo} className="underline">
          {t("gitCredentials.callback.back")}
        </Link>
      </p>
    </div>
  );
}
