export interface EnvPair {
  name: string;
  value: string;
}

export type ParsedEnv = { ok: true; pairs: EnvPair[] } | { ok: false; error: string };

/** The subset of i18next's `t` this parser needs, so it stays testable without a provider. */
export interface Translate {
  (key: string): string;
  (key: string, options: Record<string, unknown>): string;
}

// The server accepts these as environment variable names (config.proto).
const ENV_NAME = /^[A-Za-z_][A-Za-z0-9_]*$/;

/**
 * Parses a textarea of one NAME=VALUE per line. Blank lines are skipped and the
 * value is everything after the first '=', so it may contain '='. A bad line
 * is reported with its 1-based number so the user can find it.
 */
export function parseEnvText(text: string, t: Translate): ParsedEnv {
  const pairs: EnvPair[] = [];
  const seen = new Set<string>();
  const lines = text.split(/\r?\n/);
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (line.trim() === "") continue;
    const eq = line.indexOf("=");
    const lineNumber = i + 1;
    if (eq <= 0) return { ok: false, error: t("envText.wantNameValue", { line: lineNumber }) };
    const name = line.slice(0, eq);
    if (!ENV_NAME.test(name)) {
      return { ok: false, error: t("envText.invalidName", { line: lineNumber, name }) };
    }
    if (seen.has(name)) return { ok: false, error: t("envText.duplicate", { line: lineNumber, name }) };
    seen.add(name);
    pairs.push({ name, value: line.slice(eq + 1) });
  }
  return { ok: true, pairs };
}
