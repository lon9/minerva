import { describe, expect, test } from "vitest";
import css from "./styles.css?raw";

// Light tokens live in the first @theme block, dark overrides in `:root.dark`.
const darkStart = css.indexOf(":root.dark");
const lightBlock = css.slice(0, darkStart);
const darkBlock = css.slice(darkStart);

function readTokens(block: string): Map<string, string> {
  const tokens = new Map<string, string>();
  for (const m of block.matchAll(/--color-([\w-]+):\s*(hsl\([^)]*\))/g)) {
    tokens.set(m[1], m[2]);
  }
  return tokens;
}

function hslToRgb(value: string): [number, number, number] {
  const m = value.match(/hsl\(\s*([\d.]+)\s+([\d.]+)%\s+([\d.]+)%/);
  if (!m) throw new Error(`unsupported colour: ${value}`);
  const h = Number(m[1]);
  const s = Number(m[2]) / 100;
  const l = Number(m[3]) / 100;
  const a = s * Math.min(l, 1 - l);
  const f = (n: number) => {
    const k = (n + h / 30) % 12;
    return l - a * Math.max(-1, Math.min(k - 3, 9 - k, 1));
  };
  return [f(0), f(8), f(4)];
}

function luminance(value: string): number {
  const [r, g, b] = hslToRgb(value).map((c) => (c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4));
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi + 0.05) / (lo + 0.05);
}

// [foreground, background]: body text needs 4.5:1 (WCAG 1.4.3).
const textPairs: Array<[string, string]> = [
  ["foreground", "background"],
  ["card-foreground", "card"],
  ["popover-foreground", "popover"],
  ["muted-foreground", "background"],
  ["muted-foreground", "muted"],
  ["secondary-foreground", "secondary"],
  ["accent-foreground", "accent"],
  ["primary-foreground", "primary"],
  ["destructive-foreground", "destructive"],
  ["success-foreground", "success"],
  ["warning-foreground", "warning"],
  ["info-foreground", "info"],
  ["primary", "background"],
  ["destructive", "background"],
  ["success", "success-muted"],
  ["warning", "warning-muted"],
  ["info", "info-muted"],
  ["destructive", "destructive-muted"],
];

// Focus ring and control boundaries need 3:1 (WCAG 1.4.11).
const nonTextPairs: Array<[string, string]> = [
  ["ring", "background"],
  ["input", "background"],
  ["input", "card"],
  ["input", "popover"],
];

describe.each([
  ["light", readTokens(lightBlock)],
  ["dark", new Map([...readTokens(lightBlock), ...readTokens(darkBlock)])],
])("%s theme contrast", (_name, tokens) => {
  const get = (key: string): string => {
    const value = tokens.get(key);
    if (!value) throw new Error(`missing token: ${key}`);
    return value;
  };

  test.each(textPairs)("%s on %s meets 4.5:1", (fg, bg) => {
    expect(contrast(get(fg), get(bg))).toBeGreaterThanOrEqual(4.5);
  });

  test.each(nonTextPairs)("%s against %s meets 3:1", (fg, bg) => {
    expect(contrast(get(fg), get(bg))).toBeGreaterThanOrEqual(3);
  });
});
