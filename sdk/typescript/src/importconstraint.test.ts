import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, test } from "vitest";

// ADR-0152 Decision 6: the SDK depends only on generated proto code, never on the
// server-side pkg/ or services/ of this repository (mirrors sdk/go importconstraint_test.go).
const SRC = new URL(".", import.meta.url).pathname;
const SDK_ROOT = join(SRC, "..");

function walk(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const p = join(dir, name);
    return statSync(p).isDirectory() ? walk(p) : [p];
  });
}

describe("SDK import constraint", () => {
  test("no source file imports pkg/ or services/ of the repository", () => {
    // Arrange
    const files = walk(SRC).filter((f) => f.endsWith(".ts") && !f.endsWith("importconstraint.test.ts"));
    // In-package relative paths ("./services/x", "../services/x") are fine; anything else naming pkg/ or services/ is not.
    const forbidden =
      /(from|import)\s*\(?\s*["'](?!\.\/|\.\.\/services\/)[^"']*(\/pkg\/|\/services\/|github\.com\/lon9\/minerva)[^"']*["']/;

    // Act
    const offenders = files.filter((f) => forbidden.test(readFileSync(f, "utf8")));

    // Assert
    expect(offenders).toEqual([]);
  });

  test("relative imports never leave sdk/typescript/src", () => {
    // Arrange
    const files = walk(SRC).filter((f) => f.endsWith(".ts"));
    const escaping = /from\s+["'](\.\.\/)+[^"']*["']/;
    const offenders = files.filter((f) => {
      const rel = f.slice(SRC.length);
      // Only files in src/ root may use "../" to reach outside; none may.
      return !rel.includes("/") && escaping.test(readFileSync(f, "utf8"));
    });

    // Assert
    expect(offenders).toEqual([]);
    expect(SDK_ROOT.endsWith("sdk/typescript")).toBe(true);
  });

  test("package.json depends on no workspace package of this repository", () => {
    // Arrange
    const pkg = JSON.parse(readFileSync(join(SDK_ROOT, "package.json"), "utf8"));
    const deps = { ...pkg.dependencies, ...pkg.devDependencies, ...pkg.peerDependencies };

    // Act
    const internal = Object.entries(deps).filter(
      ([name, v]) => name.startsWith("@minerva/") || String(v).startsWith("workspace:"),
    );

    // Assert
    expect(internal).toEqual([]);
  });
});
