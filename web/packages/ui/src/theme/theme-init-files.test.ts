import { describe, expect, it } from "vitest";
import consoleHtml from "../../../../console/index.html?raw";
import consoleInit from "../../../../console/public/theme-init.js?raw";
import operatorHtml from "../../../../operator-console/index.html?raw";
import operatorInit from "../../../../operator-console/public/theme-init.js?raw";
import { THEME_INIT_SCRIPT } from "./theme";

// CSP is script-src 'self', so the pre-paint script ships as a static file per
// console. These tests keep each copy and its index.html reference in sync.
const consoles = [
  { name: "console", init: consoleInit, html: consoleHtml },
  { name: "operator-console", init: operatorInit, html: operatorHtml },
];

describe.each(consoles)("$name theme-init", ({ init, html }) => {
  it("serves the same script as THEME_INIT_SCRIPT", () => {
    expect(init.trim()).toBe(THEME_INIT_SCRIPT);
  });

  it("loads it from <head> before the app bundle", () => {
    const at = html.indexOf('src="/theme-init.js"');
    expect(at).toBeGreaterThan(-1);
    expect(at).toBeLessThan(html.indexOf("</head>"));
    expect(at).toBeLessThan(html.indexOf("/src/main.tsx"));
  });
});
