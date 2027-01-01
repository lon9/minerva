import { readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative, resolve } from "node:path";
import { describe, expect, it } from "vitest";

// Status colours come from the theme tokens (success / warning / info / destructive and their -muted
// pairs), which carry the dark-mode values. A raw Tailwind palette class bypasses them (DES-UX-20).
const RAW_PALETTE =
  /\b(?:bg|text|border|fill|stroke|ring|from|to|via)-(?:red|green|amber|yellow|blue|orange|emerald|sky|rose|slate|gray|zinc|neutral|stone|purple|violet|indigo|teal|cyan|lime|fuchsia|pink)-\d{2,3}\b/;

const WEB_ROOT = resolve(__dirname, "../../..");
const SOURCE_ROOTS = ["console/src", "operator-console/src", "packages/ui/src", "packages/shell/src"];

/** Categorical chart series colours are a data palette, not a status colour. */
const ALLOWED_FILES = new Set(["console/src/features/usage/usage-chart.tsx"]);

function sourceFiles(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name);
    if (statSync(path).isDirectory()) return name === "node_modules" ? [] : sourceFiles(path);
    return /\.(ts|tsx)$/.test(name) && !/\.test\.(ts|tsx)$/.test(name) ? [path] : [];
  });
}

describe("theme tokens", () => {
  it("no source file uses a raw Tailwind palette colour for state", () => {
    const offenders = SOURCE_ROOTS.flatMap((root) => sourceFiles(join(WEB_ROOT, root)))
      .map((path) => relative(WEB_ROOT, path))
      .filter((path) => !ALLOWED_FILES.has(path))
      .filter((path) => RAW_PALETTE.test(readFileSync(join(WEB_ROOT, path), "utf8")));

    expect(offenders).toEqual([]);
  });
});
