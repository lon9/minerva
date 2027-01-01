import React from "react";
import { getAppsPublicPort } from "./runtime-config";

interface HostnameLinkProps {
  hostname: string;
}

const MAX_PORT = 65535;

// appsPortSuffix is ":<port>" when the platform serves workloads on a
// non-standard port (the local dev cluster), "" otherwise.
function appsPortSuffix(): string {
  const port = Number(getAppsPublicPort());
  return Number.isInteger(port) && port > 0 && port <= MAX_PORT ? `:${port}` : "";
}

// HostnameLink shows a workload's public endpoint. The hostname is empty until
// the Orchestrator records it, and always empty for a worker Application.
export function HostnameLink({ hostname }: HostnameLinkProps): React.ReactElement | null {
  if (hostname === "") return null;
  const url = `https://${hostname}${appsPortSuffix()}`;
  return (
    <a href={url} target="_blank" rel="noopener noreferrer" className="underline">
      {url}
    </a>
  );
}
