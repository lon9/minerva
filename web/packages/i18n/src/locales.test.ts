import { describe, expect, it } from "vitest";
import en from "./locales/en.json";
import ja from "./locales/ja.json";

type Tree = { [key: string]: string | Tree };

function flatten(tree: Tree, prefix = ""): string[] {
  return Object.entries(tree).flatMap(([key, value]) =>
    typeof value === "string" ? [`${prefix}${key}`] : flatten(value, `${prefix}${key}.`),
  );
}

// i18next picks `key_one`/`key_other` by locale, and the locales need different
// category sets (en has one+other, ja only other), so compare the base key.
const PLURAL_SUFFIX = /_(zero|one|two|few|many|other)$/;
const baseKeys = (keys: string[]) => [...new Set(keys.map((k) => k.replace(PLURAL_SUFFIX, "")))].sort();

const enAllKeys = flatten(en as Tree).sort();
const jaAllKeys = flatten(ja as Tree).sort();
const enKeys = baseKeys(enAllKeys);
const jaKeys = baseKeys(jaAllKeys);

describe("locale catalogs", () => {
  it("has the same key set in en and ja", () => {
    const missingInJa = enKeys.filter((k) => !jaKeys.includes(k));
    const extraInJa = jaKeys.filter((k) => !enKeys.includes(k));
    expect({ missingInJa, extraInJa }).toEqual({ missingInJa: [], extraInJa: [] });
  });

  it("gives every English plural key both one and other forms", () => {
    const bases = enAllKeys.filter((k) => PLURAL_SUFFIX.test(k)).map((k) => k.replace(PLURAL_SUFFIX, ""));
    const incomplete = [...new Set(bases)].filter(
      (b) => !enAllKeys.includes(`${b}_one`) || !enAllKeys.includes(`${b}_other`),
    );
    expect(incomplete).toEqual([]);
  });

  it("gives every Japanese plural key the other form", () => {
    const bases = jaAllKeys.filter((k) => PLURAL_SUFFIX.test(k)).map((k) => k.replace(PLURAL_SUFFIX, ""));
    expect([...new Set(bases)].filter((b) => !jaAllKeys.includes(`${b}_other`))).toEqual([]);
  });

  it("names every key segment in lowerCamelCase", () => {
    const bad = enKeys.filter((k) => k.split(".").some((s) => !/^[a-z][a-zA-Z0-9]*$/.test(s)));
    expect(bad).toEqual([]);
  });

  it("has no empty translations", () => {
    const empty = (tree: Tree, locale: string, prefix = ""): string[] =>
      Object.entries(tree).flatMap(([k, v]) =>
        typeof v === "string"
          ? v.trim() === ""
            ? [`${locale}:${prefix}${k}`]
            : []
          : empty(v, locale, `${prefix}${k}.`),
      );
    expect([...empty(en as Tree, "en"), ...empty(ja as Tree, "ja")]).toEqual([]);
  });

  it("uses the same interpolation placeholders in en and ja", () => {
    const get = (tree: Tree, path: string): string =>
      path.split(".").reduce<string | Tree>((node, seg) => (node as Tree)[seg], tree) as string;
    const placeholders = (s: string) => [...s.matchAll(/\{\{\s*(\w+)\s*\}\}/g)].map((m) => m[1]).sort();
    // ja only has the `_other` plural form, so en's `_one` is compared against it too.
    const jaKeyFor = (k: string) => (jaAllKeys.includes(k) ? k : k.replace(PLURAL_SUFFIX, "_other"));
    const mismatched = enAllKeys.filter(
      (k) =>
        JSON.stringify(placeholders(get(en as Tree, k))) !== JSON.stringify(placeholders(get(ja as Tree, jaKeyFor(k)))),
    );
    expect(mismatched).toEqual([]);
  });
});
