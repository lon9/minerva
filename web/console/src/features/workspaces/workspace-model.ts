import { WorkspaceNetwork } from "@minerva/api-client";

/** Server limits of CreateWorkspace (proto/paas/workspace/v1/workspace.proto). */
export const MAX_APPLICATIONS = 4;
export const MAX_PORTS_PER_APPLICATION = 4;
export const MAX_TTL_MINUTES = 24 * 60;
const MAX_PORT = 65535;
const SECONDS_PER_MINUTE = 60;
const NAME_PATTERN = /^[a-z0-9-]{1,40}$/;

export interface WorkspaceForm {
  readonly name: string;
  readonly image: string;
  readonly ttlMinutes: string;
  readonly internet: boolean;
  /** Application name -> TCP ports as typed ("5432, 6432"). An Application is opened when it is a key. */
  readonly applicationAccess: Readonly<Record<string, string>>;
}

export const emptyWorkspaceForm: WorkspaceForm = {
  name: "",
  image: "",
  ttlMinutes: "60",
  internet: false,
  applicationAccess: {},
};

export type WorkspaceFormField = "name" | "image" | "ttl" | "applications" | "ports";

/** The fields of CreateWorkspaceRequest the Console sets. */
export interface CreateWorkspaceInput {
  readonly projectId: string;
  readonly environmentId: string;
  readonly name: string;
  readonly displayName: string;
  readonly image: string;
  readonly network: WorkspaceNetwork;
  readonly ttlSeconds: number;
  readonly applicationAccess: { application: string; ports: number[] }[];
}

export type BuildResult =
  | { readonly ok: true; readonly request: CreateWorkspaceInput }
  | { readonly ok: false; readonly field: WorkspaceFormField };

/** Reads "5432, 6432" into ports; null when empty, malformed, out of range, repeated or more than four. */
export function parsePorts(text: string): number[] | null {
  const parts = text.split(",").map((part) => part.trim());
  if (parts.length === 0 || parts.length > MAX_PORTS_PER_APPLICATION) return null;
  const ports: number[] = [];
  for (const part of parts) {
    if (!/^\d+$/.test(part)) return null;
    const port = Number(part);
    if (port < 1 || port > MAX_PORT || ports.includes(port)) return null;
    ports.push(port);
  }
  return ports;
}

/** Validates the form the way the server will and builds the request, or names the first bad field. */
export function buildCreateWorkspaceRequest(
  scope: { readonly projectId: string; readonly environmentId: string },
  form: WorkspaceForm,
): BuildResult {
  const name = form.name.trim();
  if (!NAME_PATTERN.test(name)) return { ok: false, field: "name" };
  const image = form.image.trim();
  if (image === "") return { ok: false, field: "image" };
  const ttlText = form.ttlMinutes.trim();
  const ttlMinutes = Number(ttlText);
  if (!/^\d+$/.test(ttlText) || ttlMinutes < 1 || ttlMinutes > MAX_TTL_MINUTES) return { ok: false, field: "ttl" };

  const entries = Object.entries(form.applicationAccess);
  if (entries.length > MAX_APPLICATIONS) return { ok: false, field: "applications" };
  const applicationAccess: { application: string; ports: number[] }[] = [];
  for (const [application, text] of entries) {
    const ports = parsePorts(text);
    if (ports === null) return { ok: false, field: "ports" };
    applicationAccess.push({ application, ports });
  }

  return {
    ok: true,
    request: {
      ...scope,
      name,
      displayName: name,
      image,
      network: form.internet ? WorkspaceNetwork.INTERNET : WorkspaceNetwork.NONE,
      ttlSeconds: ttlMinutes * SECONDS_PER_MINUTE,
      applicationAccess,
    },
  };
}
