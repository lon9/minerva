import { readFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";

export interface ProfileConfig {
  endpoint: string;
  tokenUrl: string;
  clientId: string;
}

/** Reads one profile from the CLI's config.yaml (flat `key: value` lines only; no YAML dependency). */
export function loadProfile(name: string): ProfileConfig {
  const path = process.env.MINERVA_CONFIG ?? join(homedir(), ".config", "minerva", "config.yaml");
  const lines = readFileSync(path, "utf8").split("\n");
  const start = lines.indexOf(`    ${name}:`);
  if (start < 0) throw new Error(`profile ${name} not found in ${path}`);
  const fields: Record<string, string> = {};
  for (const l of lines.slice(start + 1)) {
    const m = /^ {8}(\w+):\s*(.*)$/.exec(l);
    if (!m) break;
    fields[m[1] as string] = (m[2] as string).trim();
  }
  return {
    endpoint: fields.url ?? `http://${fields.endpoint}`,
    tokenUrl: fields.token_url ?? "",
    clientId: fields.client_id ?? "minerva-cli",
  };
}
